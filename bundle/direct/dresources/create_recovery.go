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
// may be, to allow for clock skew, and still count as created by that request.
const createTimeSkew = time.Minute

// Creation is what a resource's read response says about its creation; see IResource.Creation.
type Creation struct {
	// Time is when the resource was created; zero if the response omits it.
	Time time.Time
	// HasCreator says that the read response names the principal that created the resource, as
	// Unity Catalog's created_by does. The framework then compares By with the deploying user, and
	// a By that is empty or another principal's, or an unknown deploying user, fails recovery.
	HasCreator bool
	// By is the principal that created the resource, if HasCreator: a user name, or a service
	// principal's application id.
	By string
	// ThisDeploy says that the lookup matched a mark this deploy's create request put on the
	// resource, such as a job's deployment history version, so it is used without checking Time
	// and the creator. Those cannot tell this deploy from another bundle with the same source (a
	// clone deployed by the same user at the same time); the mark can.
	ThisDeploy bool
}

// unknownCreation is a Creation for a read response that says nothing about the creation.
var unknownCreation = Creation{Time: time.Time{}, HasCreator: false, By: "", ThisDeploy: false}

// thisDeployCreation is the Creation of a resource found by a mark of this deploy; see
// Creation.ThisDeploy.
var thisDeployCreation = Creation{Time: time.Time{}, HasCreator: false, By: "", ThisDeploy: true}

// Create creates the resource from newState, as DeploymentUnit.Create does on deploy. A create
// request that fails in a way that leaves its outcome unknown is repeated if the resource marked
// the error retrySafe, and is otherwise recovered from (see recoverCreate).
func (a *Adapter) Create(ctx context.Context, newState any) (string, any, error) {
	id, remote, _, err := a.create(ctx, newState)
	return id, remote, err
}

// create is Create; repeated reports whether it repeated a retrySafe create.
func (a *Adapter) create(ctx context.Context, newState any) (id string, remote any, repeated bool, err error) {
	type created struct {
		id     string
		remote any
	}
	start := time.Now()
	// A DoCreate that reported progress made the resource, so it is neither repeated nor recovered:
	// the framework recorded it, and the next deploy's update finishes it.
	reported := false
	ctx = observeProgress(ctx, &reported)
	// Writes are tracked per attempt, so that recovery knows of the attempts the SDK repeated on its
	// own (see httptransport.WriteMayHaveApplied).
	sdkRepeated := false
	result, err := retry.With(ctx, func(ctx context.Context, err error) bool {
		safe := !reported && IsRetrySafe(ctx, err)
		repeated = repeated || safe
		return safe
	}, func(context.Context) (created, error) {
		tracked := httptransport.WithWriteTracking(ctx)
		id, remote, err := a.DoCreate(tracked, newState)
		sdkRepeated = httptransport.WriteMayHaveApplied(tracked)
		return created{id, remote}, err
	})
	if err != nil {
		if reported {
			return "", nil, repeated, UnwrapRetrySafe(err)
		}
		// A retrySafe create was repeated as long as that could help; there is nothing to look up.
		if _, ok := errors.AsType[*RetrySafeError](err); ok {
			return "", nil, repeated, UnwrapRetrySafe(err)
		}
		// DoCreate failed in a step that leaves no doubt about the outcome of its create request.
		if known, ok := errors.AsType[*knownOutcomeError](err); ok {
			return "", nil, repeated, known.err
		}
		id, remote, err = a.recoverCreate(ctx, newState, start, sdkRepeated, &reported, err)
		return id, remote, repeated, err
	}
	return result.id, result.remote, repeated, nil
}

// CanRecoverCreate reports whether the framework recovers from a create request of this resource
// type whose outcome is unknown: it can find the resource and tell when it was created, through
// IDFromState, DoRead and Creation, or through FindCreated.
func (a *Adapter) CanRecoverCreate() bool {
	return a.findCreated != nil || (a.idFromState != nil && a.creation != nil)
}

// recoverCreate handles a create request that failed with createErr. A slow create is answered
// with 504 DEADLINE_EXCEEDED, which does not say whether the resource was created, so repeating
// the request blindly can fail with "already exists" for a resource that the next deploy would
// then also fail to create. Instead, look the resource up: use it if our request created it, and
// repeat the request while it is missing. A repeat that fails because the resource exists means an
// earlier request has landed in the meantime, so the next look finds it.
//
// When a repeated request is not rejected for a resource that exists (RepeatMayDuplicate), a
// repeat after a lookup that missed the resource makes a second one, so the request is repeated at
// most once, and only after a lookup made after a pause, when a create behind a gateway timeout has
// had time to land. What is left: a create that lands after the last lookup is in no state; when
// that is the repeat, the failed deploy leaves both resources behind.
//
// Errors that leave no doubt about the outcome, a done context, and a resource type that cannot
// recover (CanRecoverCreate) return createErr as is.
func (a *Adapter) recoverCreate(ctx context.Context, newState any, start time.Time, sdkRepeated bool, reported *bool, createErr error) (string, any, error) {
	// A DoCreate that followed its failed request with a lookup hands it over (see lookedUp).
	handover, _ := errors.AsType[*lookedUpError](createErr)
	if handover != nil {
		createErr, start = handover.err, handover.sent
	}
	if ctx.Err() != nil || !a.CanRecoverCreate() {
		return "", nil, createErr
	}
	// "Already exists" after an attempt the SDK repeated on its own (sdkRepeated), such as one whose
	// connection was reset while waiting for the response, may be about the resource that attempt
	// created.
	sdkRetried := sdkRepeated && isAlreadyExistsForRecovery(createErr)
	if handover == nil && !sdkRetried && !isUncertainCreateError(ctx, createErr) {
		return "", nil, createErr
	}

	name, err := a.recoveryName(newState)
	if err != nil {
		return "", nil, err
	}
	repeatMayDuplicate, err := a.RepeatMayDuplicate(newState)
	if err != nil {
		return "", nil, err
	}

	type outcome struct {
		id     string
		remote any
		err    error
	}
	failed := func(err error) *outcome { return &outcome{id: "", remote: nil, err: err} }
	// look returns the outcome to return, or nil when the resource is missing.
	look := func() *outcome {
		var found foundResource
		var err error
		if handover != nil {
			found, err = handover.found, handover.lookupErr
			handover = nil
		} else {
			found, err = a.lookUpCreated(ctx, newState)
		}
		id, remote := found.id, found.remote
		if errors.Is(err, errNoCreatedID) {
			return failed(createErr)
		}
		if ctx.Err() != nil {
			return failed(ctx.Err())
		}
		if err == nil {
			if err := checkCreatedByUs(ctx, nameOr(name, id), found.creation, start, createErr); err != nil {
				return failed(err)
			}
			remote, err = a.UseFound(ctx, id, newState, remote)
			if err != nil {
				return failed(&recoveryError{msg: err.Error(), err: createErr, cause: err})
			}
			// A found resource may still be settling, as one the create request made can be; the
			// framework reads its Status before it counts as created.
			if a.HasStatus() {
				Pending(ctx)
			}
			// Info, not Warn: the deploy got the resource it asked for, so there is nothing to act on.
			log.Infof(ctx, "using %s, created despite the failed create request: %s", nameOr(name, id), strings.TrimSpace(diag.FormatAPIErrorSummary(createErr)))
			return &outcome{id: id, remote: remote, err: nil}
		}
		if !apierr.IsMissing(err) {
			log.Warnf(ctx, "checking whether %s was created: %s", nameOr(name, "the resource"), err)
			return failed(createErr)
		}
		return nil
	}
	// repeat sends the create request again. It returns the outcome to return, or nil with an error
	// that leaves it unknown whether the resource exists.
	repeat := func() (*outcome, error) {
		createdID, created, err := a.DoCreate(ctx, newState)
		if err == nil {
			return &outcome{id: createdID, remote: created, err: nil}, nil
		}
		if *reported {
			return failed(UnwrapRetrySafe(err)), nil
		}
		if h, ok := errors.AsType[*lookedUpError](err); ok {
			// The next look starts from DoCreate's lookup; the window keeps the earlier start.
			handover = h
			err = h.err
		}
		if known, ok := errors.AsType[*knownOutcomeError](err); ok {
			return failed(known.err), nil
		}
		err = UnwrapRetrySafe(err)
		if !isUncertainCreateError(ctx, err) && !isAlreadyExistsForRecovery(err) {
			return failed(err), nil
		}
		return nil, err
	}
	result := func(o *outcome) (string, any, error) {
		if o.err != nil {
			return "", nil, o.err
		}
		return o.id, o.remote, nil
	}

	if o := look(); o != nil {
		return result(o)
	}
	lastErr := createErr
	if repeatMayDuplicate {
		// A create behind a gateway timeout tends to land within a pause, so look again after one
		// before the single repeat, and a last time after another before giving up.
		if err := retry.Pause(ctx, lastErr); err != nil {
			return "", nil, err
		}
		if o := look(); o != nil {
			return result(o)
		}
		o, err := repeat()
		if o != nil {
			return result(o)
		}
		lastErr = err
		if err := retry.Pause(ctx, lastErr); err != nil {
			return "", nil, err
		}
		if o := look(); o != nil {
			return result(o)
		}
		return "", nil, lastErr
	}
	for range retry.MaxRetries {
		if err := retry.Pause(ctx, lastErr); err != nil {
			return "", nil, err
		}
		o, err := repeat()
		if o != nil {
			return result(o)
		}
		lastErr = err
		if o := look(); o != nil {
			return result(o)
		}
	}
	return "", nil, lastErr
}

// foundID is the ID to record for a resource found at id: the ID its state gives it as the backend
// stored it, which is what DoCreate would have returned. Unity Catalog lowercases names, so a
// config with a mixed-case name is found at its config ID but recorded under the lowercase one, as
// a successful create records it; the next plan reads it there.
func (a *Adapter) foundID(id string, remote any) string {
	if a.idFromState == nil {
		return id
	}
	remapped, err := a.RemapState(remote)
	if err != nil {
		return id
	}
	stored, err := a.IDFromState(remapped)
	if err != nil || stored == "" {
		return id
	}
	return stored
}

// recoveryName is how recovery messages name the resource a create of newState makes: its
// RecoveryName, or the ID its state gives it; "" to name it by the ID the lookup finds.
func (a *Adapter) recoveryName(newState any) (string, error) {
	if a.recoveryNameCall != nil {
		return a.RecoveryName(newState)
	}
	if a.idFromState != nil {
		return a.IDFromState(newState)
	}
	return "", nil
}

// errNoCreatedID is returned by lookUpCreated when the state does not name the resource, e.g. a
// Lakebase id left to the backend, so there is nothing to look up.
var errNoCreatedID = errors.New("the state does not name the resource")

// foundResource is a resource lookUpCreated found: the ID to record it under, its remote state and
// what its read response says about its creation.
type foundResource struct {
	id       string
	remote   any
	creation Creation
}

// lookUpCreated reads the resource a create of newState makes, through FindCreated or at the ID its
// state gives it. A missing resource fails with a 404, as DoRead does. A failed read is repeated
// while it may be transient, FindCreated as a whole, so that all of its reads are.
func (a *Adapter) lookUpCreated(ctx context.Context, newState any) (foundResource, error) {
	if a.findCreated != nil {
		found, err := retry.With(ctx, isUncertainCreateError, func(ctx context.Context) (foundResource, error) {
			id, remote, creation, err := a.FindCreated(ctx, newState)
			return foundResource{id: id, remote: remote, creation: creation}, err
		})
		if err == nil && found.id == "" {
			return found, errNoCreatedID
		}
		return found, err
	}
	id, err := a.IDFromState(newState)
	if err != nil {
		return foundResource{}, err
	}
	if id == "" {
		return foundResource{}, errNoCreatedID
	}
	remote, err := retry.With(ctx, isUncertainCreateError, func(ctx context.Context) (any, error) {
		return a.DoRead(ctx, id)
	})
	if err != nil {
		return foundResource{id: id, remote: nil, creation: unknownCreation}, err
	}
	creation, err := a.Creation(remote)
	if err != nil {
		return foundResource{id: id, remote: nil, creation: unknownCreation}, err
	}
	return foundResource{id: a.foundID(id, remote), remote: remote, creation: creation}, nil
}

func nameOr(name, fallback string) string {
	if name == "" {
		return fallback
	}
	return name
}

// checkCreatedByUs returns nil if the found resource was created by the create request that failed
// with createErr: after it was first sent (allowing for clock skew) and, where the read response
// names the creator (Creation.HasCreator), by the deploying user. Otherwise it explains why the resource is not used.
//
// Without the time check, a resource that existed before the deploy would be taken over: our
// request would have failed with "already exists" only if it reached that check. Within the time
// window, the creator tells our resource apart from one another identity created under the same name.
func checkCreatedByUs(ctx context.Context, id string, creation Creation, start time.Time, createErr error) error {
	if creation.ThisDeploy {
		return nil
	}
	if creation.Time.IsZero() {
		return &recoveryError{msg: id + " exists but has no create time, so it is not known to be created by this deployment", err: createErr, cause: nil}
	}
	if creation.Time.Before(start.Add(-createTimeSkew)) {
		return &recoveryError{msg: id + " exists but was not created by this deployment", err: createErr, cause: nil}
	}
	if !creation.HasCreator {
		return nil
	}
	me := currentUser(ctx)
	if me == "" {
		log.Warnf(ctx, "checking who created %s: the deploying identity is not known", id)
		return createErr
	}
	if creation.By != me {
		return &recoveryError{msg: fmt.Sprintf("%s exists but was created by %s, not by the deploying identity %s", id, creation.By, me), err: createErr, cause: nil}
	}
	return nil
}

// isUncertainCreateError reports whether a create request failed in a way that leaves it unknown
// whether the resource was created (see httptransport.IsUncertainWrite).
//
// Recovery looks the resource up right before repeating the request, so treating these as uncertain
// makes a duplicate only when the earlier request lands after that lookup, and not at all for a
// resource whose name the API keeps unique. repeatTokenCreate repeats the request with the same
// idempotency token, which the backend answers with what the first request created.
func isUncertainCreateError(ctx context.Context, err error) bool {
	return httptransport.IsUncertainWrite(ctx, err)
}

// sdkTime converts a create time from an SDK response for Creation.Time; nil is the zero time.
func sdkTime(t *sdktime.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// rfc3339Time converts a create time the API sends as an RFC 3339 string for Creation.Time. An
// empty or unparsable value is the zero time: no create time, so the resource is not known to be
// ours.
func rfc3339Time(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// unixMilliTime converts a create time in Unix milliseconds for Creation.Time. Zero means the
// response omits it.
func unixMilliTime(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// recoveryError says why a resource found after a failed create request is not used, and wraps
// that request's error so the bundle error output still shows its status code and details. The
// 504s these requests get carry an empty message, so the message is left out when it is empty.
type recoveryError struct {
	msg string
	err error
	// cause, if set, is the error msg comes from, e.g. a failed UseFound.
	cause error
}

func (e *recoveryError) Error() string {
	if m := e.err.Error(); m != "" {
		return e.msg + ": " + m
	}
	return e.msg
}

func (e *recoveryError) Unwrap() []error {
	if e.cause == nil {
		return []error{e.err}
	}
	return []error{e.cause, e.err}
}

// IsAlreadyExists reports whether a create request failed because the resource exists. Features,
// dashboards, vector search endpoints, AI Gateway services (checked for model provider services),
// Lakebase branches, apps and database instances answer with 409 ALREADY_EXISTS (apps observed on
// AWS, Azure and GCP, 2026-12; database instances per the backend's CreateDatabaseInstance handler,
// not observed on a workspace); serving endpoints, Unity Catalog volumes and registered models with
// 400 RESOURCE_ALREADY_EXISTS; Unity Catalog uses a code per object type, such as
// CATALOG_ALREADY_EXISTS and SCHEMA_ALREADY_EXISTS. Any code ending in _ALREADY_EXISTS is matched.
// One about another object type, such as TABLE_ALREADY_EXISTS for a volume whose name a table
// holds, is harmless: recovery's lookup does not find the resource, and the repeated create fails
// with the same error, which is returned.
func IsAlreadyExists(err error) bool {
	if errors.Is(err, apierr.ErrAlreadyExists) || errors.Is(err, apierr.ErrResourceAlreadyExists) {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && strings.HasSuffix(apiErr.ErrorCode, "_ALREADY_EXISTS")
}

// isAlreadyExistsForRecovery is IsAlreadyExists, for create recovery only, also matching the
// answers that have no error code of their own. Lakebase projects, databases and roles answer a
// taken name with 400 BAD_REQUEST, e.g. "A project with this resource name already exists in the
// workspace."; cluster policies with 400 INVALID_PARAMETER_VALUE, "Cluster Policy with name `NAME`
// already exists", so the message is matched. Pipelines answer with 409 RESOURCE_CONFLICT when
// another pipeline has the name. A match only leads to another lookup and the create-time check,
// so matching too much cannot take over a resource; matching too little fails a deploy that could
// have recovered. They stay out of IsAlreadyExists, which also decides whether the framework
// waits for a deleting resource that holds the name and repeats the create.
func isAlreadyExistsForRecovery(err error) bool {
	if IsAlreadyExists(err) {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	if apiErr.ErrorCode == "RESOURCE_CONFLICT" {
		return apiErr.StatusCode == http.StatusConflict
	}
	return apiErr.StatusCode == http.StatusBadRequest && strings.Contains(apiErr.Message, "already exists")
}

// observeProgress returns ctx with [Progress] also setting *reported, and still reporting to the
// framework.
func observeProgress(ctx context.Context, reported *bool) context.Context {
	next, _ := ctx.Value(progressKeyType{}).(ProgressFunc)
	return WithProgress(ctx, func(id string, state any, step string) {
		*reported = true
		if next != nil {
			next(id, state, step)
		}
	})
}

// lookedUpError is a failed create request that DoCreate followed with the lookup FindCreated does;
// see lookedUp.
type lookedUpError struct {
	err       error
	sent      time.Time
	found     foundResource
	lookupErr error
}

func (e *lookedUpError) Error() string { return e.err.Error() }
func (e *lookedUpError) Unwrap() error { return e.err }

// lookedUp wraps err, the failure of a create request that may have applied and was sent at sent,
// with the lookup DoCreate made after it: what FindCreated would return for it, or lookupErr. For a
// DoCreate whose own retries span more than one create request, such as an app's wait for a
// deleting app of the same name. Recovery then starts from that lookup instead of reading the
// resource again, so a failed second read cannot leave a found resource untracked, and accepts
// only a resource created since sent rather than since the first request.
func lookedUp(err error, sent time.Time, id string, remote any, creation Creation, lookupErr error) error {
	return &lookedUpError{err: err, sent: sent, found: foundResource{id: id, remote: remote, creation: creation}, lookupErr: lookupErr}
}
