package dresources

import (
	"context"
)

// StateSaver lets DoCreate and DoUpdate record the resource's state before the operation
// finishes. A create that waits for the resource to become ready saves its state as soon as the
// resource exists (waitAfterCreate does it): if the deploy is interrupted or the wait fails, the
// next deploy finds the resource in state instead of creating a second one. The framework still saves the final state
// once DoCreate or DoUpdate returns.
//
// A nil *StateSaver discards saves, for callers that run an operation outside a deploy.
type StateSaver struct {
	save func(ctx context.Context, id string, state any) error

	// createWaitSkipped records that DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT skipped or cut short
	// the wait in DoCreate (waitAfterCreate), which then returned without an error.
	createWaitSkipped bool
}

// CreateWaitSkipped reports whether the max wait skipped or cut short the wait in DoCreate. A
// create whose wait applies what the state describes (an app's deployment) leaves it out of the
// state it returns when this is true, so the next plan applies it again.
func (s *StateSaver) CreateWaitSkipped() bool {
	return s != nil && s.createWaitSkipped
}

// NewStateSaver returns a saver that records an unfinished operation's state with save.
func NewStateSaver(save func(ctx context.Context, id string, state any) error) *StateSaver {
	return &StateSaver{save: save, createWaitSkipped: false}
}

// SaveState records state for the resource at id, as the state of an operation still in
// progress. state must be the resource's state type. On an error the caller returns it without
// waiting: the resource is not tracked, and continuing would only add work the next deploy
// cannot see.
func (s *StateSaver) SaveState(ctx context.Context, id string, state any) error {
	if s == nil {
		return nil
	}
	return s.save(ctx, id, state)
}

// SaveStateWith saves state with *field set to value, then restores *field. Use it to record a
// field the operation has not applied yet at its current remote value (for example
// published=false before a publish), so the next plan sees the difference when the operation
// does not finish.
func SaveStateWith[F any](ctx context.Context, s *StateSaver, id string, state any, field *F, value F) error {
	saved := *field
	*field = value
	defer func() { *field = saved }()
	return s.SaveState(ctx, id, state)
}
