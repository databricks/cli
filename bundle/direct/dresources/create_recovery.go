package dresources

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/databricks/cli/libs/diag"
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
}

// unknownCreation is a Creation for a read response that says nothing about the creation.
var unknownCreation = Creation{Time: time.Time{}, HasCreator: false, By: ""}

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
	result, err := retry.With(ctx, func(ctx context.Context, err error) bool {
		safe := IsRetrySafe(ctx, err)
		repeated = repeated || safe
		return safe
	}, func() (created, error) {
		id, remote, err := a.DoCreate(ctx, newState)
		return created{id, remote}, err
	})
	if err != nil {
		// A retrySafe create was repeated as long as that could help; there is nothing to look up.
		if _, ok := errors.AsType[*RetrySafeError](err); ok {
			return "", nil, repeated, UnwrapRetrySafe(err)
		}
		// DoCreate failed in a step that leaves no doubt about the outcome of its create request.
		if known, ok := errors.AsType[*knownOutcomeError](err); ok {
			return "", nil, repeated, known.err
		}
		id, remote, err = a.recoverCreate(ctx, newState, start, err)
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
// Errors that leave no doubt about the outcome, a done context, and a resource type that cannot
// recover (CanRecoverCreate) return createErr as is.
func (a *Adapter) recoverCreate(ctx context.Context, newState any, start time.Time, createErr error) (string, any, error) {
	if ctx.Err() != nil || !isUncertainCreateError(ctx, createErr) || !a.CanRecoverCreate() {
		return "", nil, createErr
	}

	name, err := a.recoveryName(newState)
	if err != nil {
		return "", nil, err
	}
	lastErr := createErr
	for attempt := 1; ; attempt++ {
		found, err := a.lookUpCreated(ctx, newState)
		id, remote := found.id, found.remote
		if errors.Is(err, errNoCreatedID) {
			return "", nil, createErr
		}
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		if err == nil {
			if err := checkCreatedByUs(ctx, nameOr(name, id), found.creation, start, createErr); err != nil {
				return "", nil, err
			}
			remote, err = a.UseFound(ctx, id, newState, remote)
			if err != nil {
				return "", nil, &recoveryError{msg: err.Error(), err: createErr, cause: err}
			}
			// Info, not Warn: the deploy got the resource it asked for, so there is nothing to act on.
			log.Infof(ctx, "using %s, created despite the failed create request: %s", nameOr(name, id), strings.TrimSpace(diag.FormatAPIErrorSummary(createErr)))
			return id, remote, nil
		}
		if !apierr.IsMissing(err) {
			log.Warnf(ctx, "checking whether %s was created: %s", nameOr(name, "the resource"), err)
			return "", nil, createErr
		}
		if attempt > retry.MaxRetries {
			return "", nil, lastErr
		}
		if err := retry.Pause(ctx, lastErr); err != nil {
			return "", nil, err
		}
		createdID, created, err := a.DoCreate(ctx, newState)
		if err == nil {
			return createdID, created, nil
		}
		if known, ok := errors.AsType[*knownOutcomeError](err); ok {
			return "", nil, known.err
		}
		err = UnwrapRetrySafe(err)
		if !isUncertainCreateError(ctx, err) && !isAlreadyExists(err) {
			return "", nil, err
		}
		lastErr = err
	}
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
		found, err := retry.With(ctx, isUncertainRead, func() (foundResource, error) {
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
	remote, err := retry.With(ctx, isUncertainRead, func() (any, error) {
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
// window, the creator tells our resource apart from one another user created under the same name.
func checkCreatedByUs(ctx context.Context, id string, creation Creation, start time.Time, createErr error) error {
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
		log.Warnf(ctx, "checking who created %s: the deploying user is not known", id)
		return createErr
	}
	if creation.By != me {
		return &recoveryError{msg: id + " exists but was created by another user", err: createErr, cause: nil}
	}
	return nil
}

// isUncertainCreateError reports whether a create request failed in a way that leaves it unknown
// whether the resource was created. Besides the transient errors retry.IsTransient covers, these are:
//   - 499 CANCELLED: the backend canceled its own handling of the request (observed on model
//     provider service creates, 2026-11), possibly after the resource was written;
//   - an HTTP/2 stream reset, e.g. "response body: stream error: stream ID N; INTERNAL_ERROR"
//     (observed on AI Gateway creates, 2026-11). It may come before or after the request was
//     handled.
//
// Recovery looks the resource up before repeating the request, so treating these as uncertain
// cannot create a duplicate.
func isUncertainCreateError(ctx context.Context, err error) bool {
	if retry.IsTransient(ctx, err) {
		return true
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		// Match the status, not apierr.ErrCancelled: a mapped error_code takes precedence over it.
		return apiErr.StatusCode == statusCanceled
	}
	// net/http bundles its http2 types unexported, so match the message of http2StreamError.
	return strings.Contains(err.Error(), "stream error: stream ID ")
}

// statusCanceled is the non-standard status the API uses for CANCELLED.
const statusCanceled = 499

// isUncertainRead reports whether the lookup after a failed create is worth repeating.
func isUncertainRead(ctx context.Context, err error) bool {
	return retry.IsTransientRead(ctx, err) || isUncertainCreateError(ctx, err)
}

// sdkTime converts a create time from an SDK response for Creation.Time; nil is the zero time.
func sdkTime(t *sdktime.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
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

// isAlreadyExists reports whether a repeated create request failed because the resource exists.
// Features, dashboards, vector search endpoints, AI Gateway services (checked for model provider
// services) and Lakebase branches answer with 409 ALREADY_EXISTS; serving endpoints, Unity Catalog
// volumes and registered models with 400 RESOURCE_ALREADY_EXISTS; database catalogs and Unity
// Catalog catalogs with 400 CATALOG_ALREADY_EXISTS; Unity Catalog schemas with 400
// SCHEMA_ALREADY_EXISTS (observed on AWS, 2026-11). Lakebase projects, databases and roles answer
// with 400 BAD_REQUEST, e.g. "A project with this resource name already exists in the workspace.";
// the API has no error code for it, so match the message.
//
// A match only leads to another lookup and the create-time check, so matching too much cannot take
// over a resource; matching too little fails a deploy that could have recovered.
func isAlreadyExists(err error) bool {
	if errors.Is(err, apierr.ErrAlreadyExists) || errors.Is(err, apierr.ErrResourceAlreadyExists) {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	switch apiErr.ErrorCode {
	case "CATALOG_ALREADY_EXISTS", "SCHEMA_ALREADY_EXISTS":
		return true
	}
	return apiErr.StatusCode == http.StatusBadRequest && strings.Contains(apiErr.Message, "already exists")
}
