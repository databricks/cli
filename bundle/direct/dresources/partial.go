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
	err   error
}

func (e *PartialStateError) Error() string { return e.err.Error() }
func (e *PartialStateError) Unwrap() error { return e.err }

// createdPartially is returned by DoCreate when the resource was created with id but step, a later
// call that configures it or the wait for it, failed with err. The deploy reports it as
// "created <resource>, but <step> failed: <err>", e.g. step "setting isolation_mode".
func createdPartially(id string, state any, step string, err error) error {
	return &PartialStateError{ID: id, State: state, err: fmt.Errorf("%s failed: %w", step, err)}
}

// updatedPartially is returned by DoUpdate when some of its calls were applied before step failed
// with err. The deploy reports it as "updated <resource>, but <step> failed: <err>".
func updatedPartially(state any, step string, err error) error {
	return &PartialStateError{ID: "", State: state, err: fmt.Errorf("%s failed: %w", step, err)}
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
