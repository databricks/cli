// Package resources is a stand-in for bundle/direct/dresources in checkwaits's tests.
package resources

import (
	"context"

	databricks "github.com/databricks/cli/tools/checkwaits/testdata/databricks-sdk-go"
)

func Progress(ctx context.Context, id string, state any, step string) {}

func Pending(ctx context.Context) {}

type State struct{ Name string }

// Good waits after Progress, does more work after the wait, and reports the rest as pending.
type Good struct{ w *databricks.WorkspaceClient }

func (r *Good) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	databricks.WaitReady()
	databricks.Create(r.w)
	Pending(ctx)
	return "id", nil, nil
}

func (r *Good) DoRead(ctx context.Context, id string) (*State, error) { return nil, nil }

func (r *Good) Status(ctx context.Context, remote *State) (int, error) { return 0, nil }

// EndsWithWait waits last, through a helper, and on one branch.
type EndsWithWait struct{ w *databricks.WorkspaceClient }

func (r *EndsWithWait) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	r.waitHelper(ctx)
	return "id", nil, nil
}

func (r *EndsWithWait) waitHelper(ctx context.Context) {
	func() { databricks.WaitReady() }()
	databricks.WaitReady()
}

func (r *EndsWithWait) DoUpdate(ctx context.Context, id string, config *State) (*State, error) {
	databricks.Create(r.w)
	if config.Name != "" {
		databricks.WaitReady()
	} else {
		databricks.Create(r.w)
	}
	return nil, nil
}

// EndsWithRead reads the resource back to return it, and waits before reporting progress.
type EndsWithRead struct{ w *databricks.WorkspaceClient }

func (r *EndsWithRead) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	databricks.WaitReady()
	Progress(ctx, "id", config, "too late")
	remote, err := r.DoRead(ctx, "id")
	return "id", remote, err
}

func (r *EndsWithRead) DoRead(ctx context.Context, id string) (*State, error) { return nil, nil }

// NoStatus reports pending without a Status method.
type NoStatus struct{}

func (r *NoStatus) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	Pending(ctx)
	return "id", nil, nil
}

// Allowed ends with a wait that the test allows.
type Allowed struct{}

func (r *Allowed) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.WaitReady()
	return "id", nil, nil
}
