package installer

import (
	"context"
	"sync/atomic"
)

// installRecordKey is the context key of the *atomic.Bool that
// WithInstallRecord puts in a context.
type installRecordKey struct{}

// WithInstallRecord returns ctx with a record of whether a global install runs
// during one CLI execution. cmd/root calls it once per execution. AutoUpdater
// does nothing after an execution that ran one: the install is as fresh as it
// gets, and one that failed was just reported. Without the record, an
// execution counts as one without a global install.
func WithInstallRecord(ctx context.Context) context.Context {
	return context.WithValue(ctx, installRecordKey{}, new(atomic.Bool))
}

// RecordGlobalInstall records that a global install runs during the execution
// of ctx. Installer.Run records every global install. The install after a
// "yes" at `auth login` also records itself before it takes the lock, so that
// AutoUpdater does nothing after it, also when another process holds the lock.
func RecordGlobalInstall(ctx context.Context) {
	if r, ok := ctx.Value(installRecordKey{}).(*atomic.Bool); ok {
		r.Store(true)
	}
}

// globalInstallRan reports whether a global install ran during the execution
// of ctx.
func globalInstallRan(ctx context.Context) bool {
	r, ok := ctx.Value(installRecordKey{}).(*atomic.Bool)
	return ok && r.Load()
}
