package dresources

import "context"

// ProgressFunc records the progress a DoCreate or DoUpdate reports with [Progress].
type ProgressFunc func(id string, state any, step string)

type progressKeyType struct{}

// WithProgress makes [Progress] calls made with the returned context report to fn. The framework
// sets it for each DoCreate and DoUpdate call.
func WithProgress(ctx context.Context, fn ProgressFunc) context.Context {
	return context.WithValue(ctx, progressKeyType{}, fn)
}

// Progress reports that the resource with id now has state, and that step comes next. Call it from
// DoCreate or DoUpdate before each step that may fail or take long, once the resource exists:
//
//	dresources.Progress(ctx, created.Name, &partial, "setting isolation_mode")
//
// The framework records state right away, so a deploy that fails or is killed during step leaves
// the resource tracked with what was applied before it. state is the desired state without what
// step and the steps after it apply, so the next plan schedules an update for what is missing and
// DoUpdate finishes it. When the call returns, the framework records its final state; when it
// fails, the error is reported as "created <resource>, but <step> failed: <err>" (or "updated
// ..."). See README.md, "Partial progress".
//
// Outside a deploy, as in unit tests that call DoCreate directly, Progress does nothing.
func Progress(ctx context.Context, id string, state any, step string) {
	if fn, ok := ctx.Value(progressKeyType{}).(ProgressFunc); ok {
		fn(id, state, step)
	}
}

type pendingKeyType struct{}

// WithPending makes [Pending] calls made with the returned context set *pending. The framework sets
// it for each DoCreate and DoUpdate call.
func WithPending(ctx context.Context, pending *bool) context.Context {
	return context.WithValue(ctx, pendingKeyType{}, pending)
}

// Pending reports that DoCreate or DoUpdate left the resource in a transitional state: once it
// returns, the framework reads the resource until its Status is no longer StatusPending, under
// DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT. Only a resource that implements Status may call it. Call it
// when the request that starts the async work succeeded, so a create or update that has nothing
// to wait for costs no read:
//
//	dresources.Pending(ctx)
//
// If DoCreate or DoUpdate also returns a remote state, the framework checks it first and reads
// only if it is still pending.
func Pending(ctx context.Context) {
	if pending, ok := ctx.Value(pendingKeyType{}).(*bool); ok {
		*pending = true
	}
}
