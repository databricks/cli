// Package resources is a stand-in for bundle/direct/dresources in checkwaits's tests.
package resources

import (
	"context"
	"time"

	databricks "github.com/databricks/cli/tools/checkwaits/testdata/databricks-sdk-go"
	"github.com/databricks/cli/tools/checkwaits/testdata/databricks-sdk-go/retries"
	"github.com/databricks/cli/tools/checkwaits/testdata/databricks-sdk-go/service/compute"
)

func Progress(ctx context.Context, id string, state any, step string) {}

func Pending(ctx context.Context) {}

type State struct{ Name string }

// Good waits after Progress, does more work after the wait, and reports the rest as pending. A poll
// that writes is a retried write, and a recovery read counts as the write it recovers.
type Good struct {
	w *databricks.WorkspaceClient
	c *compute.ClustersAPI
}

func (r *Good) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	databricks.WaitReady()
	r.recoverCreate()
	_, _ = retries.Poll[State](ctx, time.Minute, func() (*State, *retries.Err) {
		_, _ = r.c.Create()
		return nil, retries.Continues("retrying")
	})
	Pending(ctx)
	return "id", nil, nil
}

func (r *Good) DoUpdate(ctx context.Context, id string, config *State) (*State, error) {
	_, _ = r.c.Create()
	r.recoverCreate()
	return nil, nil
}

func (r *Good) recoverCreate() { _ = r.c.Get() }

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

func (r *EndsWithWait) DoUpdateWithID(ctx context.Context, id string, config *State) (string, *State, error) {
	databricks.Create(r.w)
	switch config.Name {
	case "":
		databricks.Create(r.w)
	default:
		databricks.WaitReady()
	}
	return id, nil, nil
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

// SDKWaits waits through SDK waiters and polls.
type SDKWaits struct {
	c *compute.ClustersAPI
	l *compute.LibrariesAPI
}

// DoCreate passes the waiter's method to a helper, which waits before any Progress call.
func (r *SDKWaits) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	waiter, _ := r.c.Create()
	r.run(waiter.GetWithTimeout)
	return "id", nil, nil
}

func (r *SDKWaits) run(wait func(time.Duration) error) { _ = wait(time.Minute) }

// DoUpdate ends with a poll of a status read.
func (r *SDKWaits) DoUpdate(ctx context.Context, id string, config *State) (*State, error) {
	_ = r.c.WaitGetClusterRunning()
	_, err := retries.Poll[State](ctx, time.Minute, func() (*State, *retries.Err) {
		_ = r.l.ClusterStatusByClusterId()
		return nil, retries.Continues("installing")
	})
	return nil, err
}

// SDKRead ends with an SDK read.
type SDKRead struct{ c *compute.ClustersAPI }

func (r *SDKRead) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	_, _ = r.c.Create()
	Progress(ctx, "id", config, "waiting")
	_ = r.c.WaitGetClusterRunning()
	return "id", nil, r.c.Get()
}

// RecoverIf recovers a failed create in an if: the path that skips it ends with the wait.
type RecoverIf struct{ c *compute.ClustersAPI }

func (r *RecoverIf) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	err := r.c.CreateAndWait()
	if err != nil {
		r.recoverCreate()
	}
	return "id", nil, err
}

func (r *RecoverIf) recoverCreate() { _ = r.c.Get() }

// AndWaitFirst creates and waits in one call before reporting progress.
type AndWaitFirst struct{ c *compute.ClustersAPI }

func (r *AndWaitFirst) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	_ = r.c.CreateAndWait()
	Progress(ctx, "id", config, "created")
	_, _ = r.c.Create()
	return "id", nil, nil
}
