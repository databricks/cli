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

// Shapes is a resource whose methods each end with one shape of wait, or of no wait.
type Shapes struct {
	w *databricks.WorkspaceClient
	c *compute.ClustersAPI
}

func (r *Shapes) DoRead(ctx context.Context, id string) (*State, error) { return nil, nil }

// DoCreate waits in its create recovery before any Progress call.
func (r *Shapes) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	if _, err := r.c.Create(); err != nil {
		r.recoverAfterSleep()
	}
	Progress(ctx, "id", config, "created")
	return "id", nil, nil
}

func (r *Shapes) recoverAfterSleep() {
	time.Sleep(time.Second)
	_ = r.c.Get()
}

// DoUpdate polls by hand: it reads, then sleeps until the next read.
func (r *Shapes) DoUpdate(ctx context.Context, id string, config *State) (*State, error) {
	databricks.Create(r.w)
	for range 3 {
		_ = r.c.Get()
		time.Sleep(time.Second)
	}
	return nil, nil
}

// DoUpdateWithID calls a closure that waits, through the variable that holds it.
func (r *Shapes) DoUpdateWithID(ctx context.Context, id string, config *State) (string, *State, error) {
	wait := func() { databricks.WaitReady() }
	databricks.Create(r.w)
	wait()
	return id, nil, nil
}

// SelectWait ends with a select that waits for a timer.
type SelectWait struct{ w *databricks.WorkspaceClient }

func (r *SelectWait) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
	}
	return "id", nil, nil
}

// SwitchHeader waits in a switch's init statement, which every case comes after.
type SwitchHeader struct{ w *databricks.WorkspaceClient }

func (r *SwitchHeader) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	switch err := databricks.WaitReadyErr(); err {
	case nil:
	}
	return "id", nil, nil
}

// SwitchNoDefault waits, then writes in a case: the path that takes no case ends with the wait.
func (r *SwitchHeader) DoUpdate(ctx context.Context, id string, config *State) (*State, error) {
	databricks.WaitReady()
	switch config.Name {
	case "x":
		databricks.Create(r.w)
	}
	return nil, nil
}

// IfCondition waits in an if condition: the path that skips the body ends with it.
type IfCondition struct{ w *databricks.WorkspaceClient }

func (r *IfCondition) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	if databricks.WaitReadyErr() != nil {
		databricks.Create(r.w)
	}
	return "id", nil, nil
}

// DoUpdate waits, then calls a helper that writes on some paths only.
func (r *IfCondition) DoUpdate(ctx context.Context, id string, config *State) (*State, error) {
	databricks.WaitReady()
	r.maybeCreate(config)
	return nil, nil
}

func (r *IfCondition) maybeCreate(config *State) {
	if config.Name != "" {
		databricks.Create(r.w)
	}
}

// LoopEnding ends with a loop whose body waits.
type LoopEnding struct{ w *databricks.WorkspaceClient }

func (r *LoopEnding) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	for range 3 {
		databricks.WaitReady()
	}
	return "id", nil, nil
}

// HelperWriteInPoll ends with a poll that writes through a helper: a retried write, not a wait.
type HelperWriteInPoll struct {
	w *databricks.WorkspaceClient
	c *compute.ClustersAPI
}

func (r *HelperWriteInPoll) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	_, err := retries.Poll[State](ctx, time.Minute, func() (*State, *retries.Err) {
		_ = r.c.Get()
		r.create()
		return nil, retries.Continues("retrying")
	})
	return "id", nil, err
}

func (r *HelperWriteInPoll) create() { databricks.Create(r.w) }

// pendingOutsideAResource reports pending from a function that is no resource's method.
func pendingOutsideAResource(ctx context.Context) {
	Pending(ctx)
}

// VarClosure calls a closure declared with var, which waits.
type VarClosure struct{ w *databricks.WorkspaceClient }

func (r *VarClosure) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	var wait = func() { databricks.WaitReady() }
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	wait()
	return "id", nil, nil
}

// DoUpdate waits in a switch's tag, which every case comes after.
func (r *VarClosure) DoUpdate(ctx context.Context, id string, config *State) (*State, error) {
	databricks.Create(r.w)
	switch databricks.WaitReadyErr() {
	case nil:
	}
	return nil, nil
}

// TypeSwitchHeader waits in a type switch's init statement.
type TypeSwitchHeader struct{ w *databricks.WorkspaceClient }

func (r *TypeSwitchHeader) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	databricks.Create(r.w)
	Progress(ctx, "id", config, "waiting")
	switch err := databricks.WaitReadyErr(); err.(type) {
	case nil:
	}
	return "id", nil, nil
}

// RecursiveClosure calls a closure that calls itself: the check must not loop.
type RecursiveClosure struct{ w *databricks.WorkspaceClient }

func (r *RecursiveClosure) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	var again func(n int)
	again = func(n int) {
		if n > 0 {
			again(n - 1)
		}
	}
	databricks.Create(r.w)
	again(3)
	return "id", nil, nil
}

// ClosureRunsBeforeProgress writes its waiting closure before the create and runs it after,
// before any Progress call: it counts where it runs.
type ClosureRunsBeforeProgress struct{ w *databricks.WorkspaceClient }

func (r *ClosureRunsBeforeProgress) DoCreate(ctx context.Context, config *State) (string, *State, error) {
	wait := func() { databricks.WaitReady() }
	databricks.Create(r.w)
	wait()
	Progress(ctx, "id", config, "created")
	databricks.Create(r.w)
	return "id", nil, nil
}
