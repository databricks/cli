package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

// createTimeSkew is how much earlier than our first create request a found resource's create time
// may be and still count as created by that request, with the time of the request taken from this
// machine's clock. It allows for that clock running ahead of the server's.
const createTimeSkew = time.Minute

// serverCreateTimeSkew is the same allowance with the time of the request taken from the server's
// clock: the Date header is truncated to the second, and the clocks of the gateway that sets it
// and of the service that sets the create time can differ slightly.
const serverCreateTimeSkew = 5 * time.Second

// createRecovery describes a create request that failed, for a resource whose name the bundle
// chooses and the API keeps unique, or whose create request marks it as this deploy's (see
// recoverStampedCreate). T is the SDK type the lookup returns and R the result of
// DoCreate's create step; for most resources R is *T (see useFound and repeatCreate).
type createRecovery[T, R any] struct {
	// name identifies the resource in messages, e.g. the endpoint name or the dashboard path.
	name string
	// start is when the first create request this recovery covers was sent.
	start time.Time
	// get looks the resource up by name. It must fail with a 404 when the resource is missing.
	get func(ctx context.Context) (*T, error)
	// createTime returns when the found resource was created, or false if the response omits it.
	// Unused by recoverStampedCreate.
	createTime func(found *T) (time.Time, bool)
	// use turns a found resource that this deployment created into the result, e.g. by waiting for
	// it to become ready.
	use func(ctx context.Context, found *T) (R, error)
	// alreadyExists reports whether a repeated create request failed because the name is taken:
	// IsAlreadyExists, or isAlreadyExistsOrBadRequest for the Lakebase resources and cluster
	// policies, which answer with a 400.
	alreadyExists func(err error) bool
	// createdBy, if set, returns the user name or service principal application id that created
	// the found resource. Within the create-time window, it tells our resource apart from one that
	// another identity created under the same name.
	createdBy func(found *T) string
	// create repeats the create request. On success it returns finish, which completes the create,
	// e.g. by waiting for the operation the request started. An error from finish is not a failed
	// create request, so it is returned as is.
	create func(ctx context.Context) (finish func() (R, error), err error)
}

// useFound is createRecovery.use for a create whose result is the resource the lookup returns.
func useFound[T any](_ context.Context, found *T) (*T, error) {
	return found, nil
}

// repeatCreate is createRecovery.create for a create request that returns the result itself.
func repeatCreate[R any](create func(ctx context.Context) (R, error)) func(ctx context.Context) (func() (R, error), error) {
	return func(ctx context.Context) (func() (R, error), error) {
		created, err := create(ctx)
		if err != nil {
			return nil, err
		}
		return func() (R, error) { return created, nil }, nil
	}
}

// recoverCreate handles a create request that failed with createErr. A slow create is answered
// with 504 DEADLINE_EXCEEDED, which does not say whether the resource was created, so repeating
// the request blindly can fail with "already exists" for a resource that the next deploy would
// then also fail to create. Instead, look the resource up: use it if our request created it, and
// repeat the request while it is missing. A repeat that fails because the resource exists means an
// earlier request has landed in the meantime, so the next look finds it.
//
// Errors that leave no doubt about the outcome, and a done context, are returned as is.
//
// This is the one implementation of this recovery in DoCreate; TestCreateRecoveryCoverage checks that
// every resource either uses it, marks an idempotent create retrySafe, repeats a create that carries
// an idempotency token with repeatTokenCreate, has a create_time_field (the framework's recovery, see
// DeploymentUnit.Create), or is listed in createRecoveryOptOut.
func recoverCreate[T, R any](ctx context.Context, rc createRecovery[T, R], createErr error) (R, error) {
	return recoverCreateChecked(ctx, rc, rc.checkCreatedInWindow, false, createErr)
}

// recoverStampedCreate is recoverCreate for a resource whose create request marks it as this
// deploy's, such as a job or pipeline stamped with its deployment history version. rc.get must
// return only a resource with that mark, so the found resource is used as is: the create-time window
// and createdBy, which cannot tell this deploy from another bundle with the same source (a
// clone deployed by the same user at the same time), are not checked, and rc.start,
// rc.createTime and rc.createdBy are ignored.
//
// repeatMayDuplicate is set when a repeated create request is not rejected for a resource that
// exists, as for jobs, whose names are not unique. A repeat after a lookup that missed the resource
// then makes a second one, so the request is repeated at most once, and only after a lookup made
// after a pause, when a create behind a gateway timeout has had time to land. What is left: a create
// that lands after the last lookup is in no state; when that is the repeat, the failed deploy leaves
// both resources behind.
func recoverStampedCreate[T, R any](ctx context.Context, rc createRecovery[T, R], repeatMayDuplicate bool, createErr error) (R, error) {
	return recoverCreateChecked(ctx, rc, func(context.Context, *T, error) error { return nil }, repeatMayDuplicate, createErr)
}

// recoverCreateChecked implements recoverCreate. check returns nil if the found resource was
// created by this deployment, and otherwise the error to return instead of using it. The create
// request is repeated once when repeatMayDuplicate is set (see recoverStampedCreate), and otherwise
// up to retry.MaxRetries times.
func recoverCreateChecked[T, R any](ctx context.Context, rc createRecovery[T, R], check func(ctx context.Context, found *T, createErr error) error, repeatMayDuplicate bool, createErr error) (R, error) {
	var zero R
	if ctx.Err() != nil {
		return zero, createErr
	}
	// "Already exists" after an attempt the SDK retried on its own, such as one whose connection was
	// reset while waiting for the response, may be about the resource that attempt created.
	sdkRetried := rc.alreadyExists(createErr) && httptransport.WriteMayHaveApplied(ctx)
	if !sdkRetried && !isUncertainCreateError(ctx, createErr) {
		return zero, createErr
	}

	// look returns done with the result or error to return, or not done when the resource is missing.
	look := func() (R, bool, error) {
		found, err := retry.With(ctx, isUncertainCreateError, func(ctx context.Context) (*T, error) {
			return rc.get(ctx)
		})
		if ctx.Err() != nil {
			return zero, true, ctx.Err()
		}
		if err == nil {
			if err := check(ctx, found, createErr); err != nil {
				return zero, true, err
			}
			result, err := rc.use(ctx, found)
			if err != nil {
				return zero, true, err
			}
			// Info, not Warn: the deploy got the resource it asked for, so there is nothing to act on.
			log.Infof(ctx, "using %s, created despite the failed create request: %s", rc.name, strings.TrimSpace(diag.FormatAPIErrorSummary(createErr)))
			return result, true, nil
		}
		if !apierr.IsMissing(err) {
			log.Warnf(ctx, "checking whether %s was created: %s", rc.name, err)
			return zero, true, createErr
		}
		return zero, false, nil
	}
	// repeat sends the create request again. It returns done with the result or error to return, or
	// not done with an error that leaves it unknown whether the resource exists.
	repeat := func() (R, bool, error) {
		finish, err := rc.create(ctx)
		if err == nil {
			result, err := finish()
			return result, true, err
		}
		if !isUncertainCreateError(ctx, err) && !rc.alreadyExists(err) {
			return zero, true, err
		}
		return zero, false, err
	}

	if result, done, err := look(); done {
		return result, err
	}
	lastErr := createErr
	if repeatMayDuplicate {
		// A create behind a gateway timeout tends to land within a pause, so look again after one
		// before the single repeat, and a last time after another before giving up.
		if err := retry.Pause(ctx, lastErr); err != nil {
			return zero, err
		}
		if result, done, err := look(); done {
			return result, err
		}
		result, done, err := repeat()
		if done {
			return result, err
		}
		lastErr = err
		if err := retry.Pause(ctx, lastErr); err != nil {
			return zero, err
		}
		if result, done, err := look(); done {
			return result, err
		}
		return zero, lastErr
	}
	for range retry.MaxRetries {
		if err := retry.Pause(ctx, lastErr); err != nil {
			return zero, err
		}
		result, done, err := repeat()
		if done {
			return result, err
		}
		lastErr = err
		if result, done, err := look(); done {
			return result, err
		}
	}
	return zero, lastErr
}

// checkCreatedInWindow is recoverCreate's check: found was created no earlier than the first
// request, allowing for clock skew, and by the deploying identity when createdBy is set.
func (rc createRecovery[T, R]) checkCreatedInWindow(ctx context.Context, found *T, createErr error) error {
	created, ok := rc.createTime(found)
	if rc.createdBy == nil {
		return checkWindow(ctx, rc.name, rc.start, created, ok, "", false, createErr)
	}
	return checkWindow(ctx, rc.name, rc.start, created, ok, rc.createdBy(found), true, createErr)
}

// CheckCreated returns nil if remote, the resource a create request named name found after it failed
// with createErr, was created by this deployment, and otherwise the error to report instead. It is
// the window and creator check of recoverCreate, for a resource whose config has a create_time_field
// and, if it has one, a creator_field. start is when the create request was first sent.
func (a *Adapter) CheckCreated(ctx context.Context, name string, remote any, start time.Time, createErr error) error {
	created, ok := a.createTime(remote)
	if a.creatorPath == nil {
		return checkWindow(ctx, name, start, created, ok, "", false, createErr)
	}
	return checkWindow(ctx, name, start, created, ok, a.creator(remote), true, createErr)
}

// checkWindow returns nil if a resource found by name was created no earlier than the first create
// request, sent at start (see earliestCreateTime), and by the deploying identity when checkCreator
// is set. createErr is the failed create's error. ok is false when the response omits the create time.
func checkWindow(ctx context.Context, name string, start, created time.Time, ok bool, creator string, checkCreator bool, createErr error) error {
	// Without the time check, a resource that existed before the deploy would be taken over:
	// our request would have failed with "already exists" only if it reached that check.
	if !ok {
		return &recoveryError{msg: name + " exists but has no create time, so it is not known to be created by this deployment", err: createErr}
	}
	if created.Before(earliestCreateTime(start, time.Since(start), createErr)) {
		return &recoveryError{msg: name + " exists but was not created by this deployment", err: createErr}
	}
	if !checkCreator {
		return nil
	}
	me := currentUser(ctx)
	if me == "" {
		log.Warnf(ctx, "checking who created %s: the deploying identity is not known", name)
		return createErr
	}
	if creator != me {
		return &recoveryError{msg: fmt.Sprintf("%s exists but was created by %s, not by the deploying identity %s", name, creator, me), err: createErr}
	}
	return nil
}

// earliestCreateTime returns the earliest create time that a resource created by our first create
// request can have. That request was sent at start, elapsed ago, and failed with createErr.
//
// The server sets the create time by its own clock, so a bound from this machine's clock alone
// depends on that clock: one that runs behind lets through a resource created that much before the
// request. When the failed response says what time it was on the server (its Date header), the
// request was sent no earlier than that time less elapsed, by the server's clock. A found resource
// has to pass both bounds, so a wrong Date, e.g. from a proxy that answered in the server's place,
// can only make the check stricter.
func earliestCreateTime(start time.Time, elapsed time.Duration, createErr error) time.Time {
	earliest := start.Add(-createTimeSkew)
	if apiErr, ok := errors.AsType[*apierr.APIError](createErr); ok && apiErr.ResponseWrapper != nil && apiErr.ResponseWrapper.Response != nil {
		serverNow, err := http.ParseTime(apiErr.ResponseWrapper.Response.Header.Get("Date"))
		if err == nil {
			if byServerClock := serverNow.Add(-elapsed - serverCreateTimeSkew); byServerClock.After(earliest) {
				earliest = byServerClock
			}
		}
	}
	return earliest
}

// isUncertainCreateError reports whether a create request failed in a way that leaves it unknown
// whether the resource was created (see httptransport.IsUncertainWrite).
//
// recoverCreate looks the resource up right before repeating the request, so treating these as
// uncertain makes a duplicate only when the earlier request lands after that lookup, and not at all
// for a resource whose name the API keeps unique. repeatTokenCreate repeats the request with the
// same idempotency token, which the backend answers with what the first request created.
func isUncertainCreateError(ctx context.Context, err error) bool {
	return httptransport.IsUncertainWrite(ctx, err)
}

// sdkTime converts a create time from an SDK response for createRecovery.createTime.
func sdkTime(t *sdktime.Time) (time.Time, bool) {
	if t == nil {
		return time.Time{}, false
	}
	return t.AsTime(), true
}

// rfc3339Time converts a create time the API sends as an RFC 3339 string for
// createRecovery.createTime. An empty or unparsable value means the response omits it.
func rfc3339Time(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// unixMilliTime converts a create time in Unix milliseconds for createRecovery.createTime. Zero
// means the response omits it.
func unixMilliTime(ms int64) (time.Time, bool) {
	return time.UnixMilli(ms), ms != 0
}

// recoveryError says why a resource found after a failed create request is not used, and wraps
// that request's error so the bundle error output still shows its status code and details. The
// 504s these requests get carry an empty message, so the message is left out when it is empty.
type recoveryError struct {
	msg string
	err error
}

func (e *recoveryError) Error() string {
	if m := e.err.Error(); m != "" {
		return e.msg + ": " + m
	}
	return e.msg
}

func (e *recoveryError) Unwrap() error { return e.err }

// NotUsedError is the error for a resource found after a failed create request that is not used,
// for the reason msg gives; it wraps createErr (see recoveryError).
func NotUsedError(msg string, createErr error) error {
	return &recoveryError{msg: msg, err: createErr}
}

// IsNotUsed reports whether err refuses a resource found after a failed create request (see
// NotUsedError and CheckCreated).
func IsNotUsed(err error) bool {
	_, ok := errors.AsType[*recoveryError](err)
	return ok
}

// IsAlreadyExists reports whether a create request failed because the resource exists. Features,
// dashboards, vector search endpoints, AI Gateway services (checked for model provider services),
// Lakebase branches, apps and database instances answer with 409 ALREADY_EXISTS; serving endpoints,
// Unity Catalog volumes and registered models with 400 RESOURCE_ALREADY_EXISTS; Unity Catalog uses a
// code per object type, such as CATALOG_ALREADY_EXISTS and SCHEMA_ALREADY_EXISTS. Any code ending
// in _ALREADY_EXISTS is matched. One about another object type, such as TABLE_ALREADY_EXISTS for a
// volume whose name a table holds, is harmless: recovery's lookup does not find the resource, and
// the repeated create fails with the same error, which is returned.
func IsAlreadyExists(err error) bool {
	if errors.Is(err, apierr.ErrAlreadyExists) || errors.Is(err, apierr.ErrResourceAlreadyExists) {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	return strings.HasSuffix(apiErr.ErrorCode, "_ALREADY_EXISTS")
}

// isAlreadyExistsOrBadRequest is IsAlreadyExists for APIs that also answer a create of an existing
// name with a 400 whose error code they use for other invalid requests too, so the message is
// matched. Lakebase projects, databases and roles send 400 BAD_REQUEST, e.g. "A project with this
// resource name already exists in the workspace."; cluster policies send 400
// INVALID_PARAMETER_VALUE, "Cluster Policy with name `NAME` already exists".
func isAlreadyExistsOrBadRequest(err error) bool {
	if IsAlreadyExists(err) {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && apiErr.StatusCode == http.StatusBadRequest && strings.Contains(apiErr.Message, "already exists")
}
