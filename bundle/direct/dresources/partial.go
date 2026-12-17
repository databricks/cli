package dresources

import (
	"errors"
	"fmt"
	"reflect"
)

// PartialStateError reports that DoCreate or DoUpdate failed after it changed the resource. The
// framework records State, so the next plan applies only what the failed call left undone,
// instead of creating the resource again or comparing it against stale state. Only DoCreate and
// DoUpdate may return it; DoUpdateWithID does not record a partial state.
type PartialStateError struct {
	// ID is the id of the resource that DoCreate created. Empty for DoUpdate, which keeps its id.
	ID string
	// State describes what the resource has now: the desired state without what failed to apply.
	State any
	// Remote is the remote state DoCreate got before the failure, or nil. The framework records
	// it as for a successful create, which also records the internal ID.
	Remote any
	err    error
}

func (e *PartialStateError) Error() string { return e.err.Error() }
func (e *PartialStateError) Unwrap() error { return e.err }

// createdPartially is returned by DoCreate when the resource was created with id but a later
// call that configures it, or the wait for it, failed with err. remote is the remote state DoCreate
// has, or nil.
func createdPartially(id string, state, remote any, err error) error {
	return &PartialStateError{ID: id, State: state, Remote: remote, err: err}
}

// updatedPartially is returned by DoUpdate when some of its calls were applied before one failed
// with err.
func updatedPartially(state any, err error) error {
	return &PartialStateError{ID: "", State: state, Remote: nil, err: err}
}

// AsPartialState returns the partial state that err carries, or nil. A state of another type is a
// mistake in the resource and is reported instead of being saved.
func (a *Adapter) AsPartialState(err error) (*PartialStateError, error) {
	partial, ok := errors.AsType[*PartialStateError](err)
	if !ok {
		return nil, nil
	}
	if got := reflect.TypeOf(partial.State); got != a.StateType() {
		return nil, fmt.Errorf("internal error: partial state has type %s, expected %s", got, a.StateType())
	}
	return partial, nil
}
