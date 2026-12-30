package locker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakefs"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/retry/retryfiler"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eofFiler fails the first `failures` writes with the error net/http returns when the connection
// is cut mid-response. The write numbered appliedOn (1-based, 0 for none) still writes the file
// before failing, like a request the server applied before the connection was cut.
type eofFiler struct {
	filer.Filer
	failures  int
	appliedOn int
	writes    int
}

func (f *eofFiler) Write(ctx context.Context, path string, reader io.Reader, mode ...filer.WriteMode) error {
	f.writes++
	if f.writes > f.failures {
		return f.Filer.Write(ctx, path, reader, mode...)
	}
	if f.writes == f.appliedOn {
		if err := f.Filer.Write(ctx, path, reader, mode...); err != nil {
			return err
		}
	}
	return &url.Error{Op: "Post", URL: "https://example.com/" + path, Err: io.ErrUnexpectedEOF}
}

func newTestLocker(t *testing.T, f filer.Filer) *Locker {
	return &Locker{
		filer:     f,
		TargetDir: t.TempDir(),
		State:     &LockState{ID: uuid.New(), User: "tester"},
	}
}

func TestLockRetriesUnexpectedEOF(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")

	tests := []struct {
		name      string
		failures  int
		appliedOn int
	}{
		// The retry creates the lock.
		{name: "not applied", failures: 1, appliedOn: 0},
		// The retry fails with "already exists" and the read-back finds our lock.
		{name: "applied", failures: 1, appliedOn: 1},
		// Retries run out, but the last attempt was applied: the read-back finds our lock.
		{name: "last attempt applied", failures: 3, appliedOn: 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			local, err := filer.NewLocalClient(t.TempDir())
			require.NoError(t, err)
			f := &eofFiler{Filer: local, failures: tc.failures, appliedOn: tc.appliedOn}
			locker := newTestLocker(t, f)

			require.NoError(t, locker.Lock(ctx, false))
			assert.True(t, locker.Active)
			assert.Equal(t, min(tc.failures+1, 3), f.writes)
		})
	}
}

func TestLockFailsWhenEveryAttemptHitsUnexpectedEOF(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	f := &eofFiler{Filer: local, failures: 3}
	locker := newTestLocker(t, f)

	err = locker.Lock(ctx, false)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.False(t, locker.Active)
	assert.Equal(t, 3, f.writes)
}

// lateFiler fails the first `failures` writes with the SDK's inactivity timeout without applying
// them. applyLate then applies the first of them, as the server does with a request it was still
// processing.
type lateFiler struct {
	filer.Filer
	failures int
	writes   int
	stalled  []byte
}

func (f *lateFiler) Write(ctx context.Context, path string, reader io.Reader, mode ...filer.WriteMode) error {
	f.writes++
	if f.writes > f.failures {
		return f.Filer.Write(ctx, path, reader, mode...)
	}
	if f.stalled == nil {
		body, err := io.ReadAll(reader)
		if err != nil {
			return err
		}
		f.stalled = body
	}
	return &url.Error{Op: "Post", URL: "https://example.com/" + path, Err: errors.New("request timed out after 1m30s of inactivity")}
}

func (f *lateFiler) applyLate(t *testing.T) {
	require.NoError(t, f.Filer.Write(t.Context(), LockFileName, bytes.NewReader(f.stalled)))
}

func TestLockReplacesLockReleasedBeforeLateWrite(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")

	f := &lateFiler{Filer: local, failures: 1}
	first := newTestLocker(t, f)
	first.ReleasedLocksPath = released
	require.NoError(t, first.Lock(ctx, false))
	require.NoError(t, first.Unlock(ctx))
	f.applyLate(t)

	second := newTestLocker(t, local)
	second.ReleasedLocksPath = released
	require.NoError(t, second.Lock(ctx, false))
	state, err := second.GetActiveLockState(ctx)
	require.NoError(t, err)
	assert.Equal(t, second.State.ID, state.ID)
}

func TestLockReplacesLockLeftByFailedLock(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")

	// Every attempt times out; the first is applied after Lock gave up.
	f := &lateFiler{Filer: local, failures: 3}
	first := newTestLocker(t, f)
	first.ReleasedLocksPath = released
	require.Error(t, first.Lock(ctx, false))
	f.applyLate(t)

	second := newTestLocker(t, local)
	second.ReleasedLocksPath = released
	require.NoError(t, second.Lock(ctx, false))
}

func TestLockKeepsLockNotReleasedHere(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")

	// A lock released after an uncertain write is recorded, but a different, live lock is kept.
	f := &lateFiler{Filer: local, failures: 1}
	first := newTestLocker(t, f)
	first.ReleasedLocksPath = released
	require.NoError(t, first.Lock(ctx, false))
	require.NoError(t, first.Unlock(ctx))

	other := newTestLocker(t, local)
	require.NoError(t, other.Lock(ctx, false))

	second := newTestLocker(t, local)
	second.ReleasedLocksPath = released
	err = second.Lock(ctx, false)
	require.ErrorContains(t, err, "deploy lock acquired by tester")
	assert.True(t, other.Active)
	state, err := second.GetActiveLockState(ctx)
	require.NoError(t, err)
	assert.Equal(t, other.State.ID, state.ID)
}

// deleteFailingFiler fails every delete without applying it, as when the request times out.
type deleteFailingFiler struct {
	filer.Filer
	deletes int

	// onDelete runs on every delete, e.g. to move the clock as a slow, retried delete does.
	onDelete func()
}

func (f *deleteFailingFiler) Delete(ctx context.Context, path string, mode ...filer.DeleteMode) error {
	f.deletes++
	if f.onDelete != nil {
		f.onDelete()
	}
	return &url.Error{Op: "Post", URL: "https://example.com/" + path, Err: errors.New("request timed out after 1m30s of inactivity")}
}

func TestLockReplacesLockLeftByFailedUnlock(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")
	now := time.Now()
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = time.Now })

	first := newTestLocker(t, &deleteFailingFiler{Filer: local})
	first.ReleasedLocksPath = released
	require.NoError(t, first.Lock(ctx, false))
	require.Error(t, first.Unlock(ctx))

	// The failed delete may still land, so the lock is kept while it can: replacing it now would
	// let that delete remove the new lock.
	f := &deleteFailingFiler{Filer: local}
	second := newTestLocker(t, f)
	second.ReleasedLocksPath = released
	require.ErrorContains(t, second.Lock(ctx, false), "deploy lock acquired by tester")
	assert.Equal(t, 0, f.deletes)

	now = now.Add(pendingDeleteWindow)
	third := newTestLocker(t, local)
	third.ReleasedLocksPath = released
	require.NoError(t, third.Lock(ctx, false))
	state, err := third.GetActiveLockState(ctx)
	require.NoError(t, err)
	assert.Equal(t, third.State.ID, state.ID)
}

// deleteThenTimeoutFiler applies the first delete but answers it with a timeout, and runs
// afterDelete in between, as when another deployer takes the lock before the retry.
type deleteThenTimeoutFiler struct {
	filer.Filer
	afterDelete func()
	deletes     int
}

func (f *deleteThenTimeoutFiler) Delete(ctx context.Context, path string, mode ...filer.DeleteMode) error {
	f.deletes++
	err := f.Filer.Delete(ctx, path, mode...)
	if f.deletes > 1 || err != nil {
		return err
	}
	f.afterDelete()
	return &url.Error{Op: "Post", URL: "https://example.com/" + path, Err: errors.New("request timed out after 1m30s of inactivity")}
}

func TestStaleLockRemovalKeepsLockTakenBeforeRetry(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")

	leaveStaleLock(t, ctx, local, released)

	other := newTestLocker(t, local)
	f := &deleteThenTimeoutFiler{Filer: local, afterDelete: func() {
		require.NoError(t, other.Lock(ctx, false))
	}}
	second := newTestLocker(t, retryfiler.New(f))
	second.ReleasedLocksPath = released
	err = second.Lock(ctx, false)
	require.ErrorContains(t, err, "deploy lock acquired by tester")
	assert.Equal(t, 1, f.deletes)
	state, err := second.GetActiveLockState(ctx)
	require.NoError(t, err)
	assert.Equal(t, other.State.ID, state.ID)
}

func TestStaleLockRemovalSendsOneDelete(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")

	leaveStaleLock(t, ctx, local, released)

	// The delete times out and may land later, so it is not sent again: a second delete could
	// remove a lock taken after the first one landed. The lock stays and Lock names its holder.
	f := &deleteFailingFiler{Filer: local}
	second := newTestLocker(t, retryfiler.New(f))
	second.ReleasedLocksPath = released
	err = second.Lock(ctx, false)
	require.ErrorContains(t, err, "deploy lock acquired by tester")
	assert.Equal(t, 1, f.deletes)
}

func TestStaleLockRemovalRemembersPendingDelete(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")
	now := time.Now()
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = time.Now })

	leaveStaleLock(t, ctx, local, released)

	// The next command's delete times out and may land later.
	second := newTestLocker(t, &deleteFailingFiler{Filer: local})
	second.ReleasedLocksPath = released
	require.ErrorContains(t, second.Lock(ctx, false), "deploy lock acquired by tester")

	// A later command does not delete the lock again while that delete may still land: it would
	// remove the lock this command then creates.
	f := &deleteFailingFiler{Filer: local}
	third := newTestLocker(t, f)
	third.ReleasedLocksPath = released
	require.ErrorContains(t, third.Lock(ctx, false), "deploy lock acquired by tester")
	assert.Equal(t, 0, f.deletes)

	// Once the window has passed, the stale lock is removed.
	now = now.Add(pendingDeleteWindow)
	fourth := newTestLocker(t, local)
	fourth.ReleasedLocksPath = released
	require.NoError(t, fourth.Lock(ctx, false))
}

// leaveStaleLock takes and releases the lock, then writes it back, as a late lock write does.
func leaveStaleLock(t *testing.T, ctx context.Context, local filer.Filer, released string) {
	stale := newTestLocker(t, local)
	stale.ReleasedLocksPath = released
	require.NoError(t, stale.Lock(ctx, false))
	data, err := json.Marshal(stale.State)
	require.NoError(t, err)
	require.NoError(t, stale.Unlock(ctx))
	require.NoError(t, local.Write(ctx, LockFileName, bytes.NewReader(data)))
}

func TestPendingDeleteWindowStartsWhenUnlockDeleteFails(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	released := filepath.Join(t.TempDir(), "released.json")
	now := time.Now()
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = time.Now })

	// The SDK can resend the delete for longer than the window before it fails.
	first := newTestLocker(t, &deleteFailingFiler{Filer: local, onDelete: func() { now = now.Add(pendingDeleteWindow) }})
	first.ReleasedLocksPath = released
	require.NoError(t, first.Lock(ctx, false))
	require.Error(t, first.Unlock(ctx))

	now = now.Add(pendingDeleteWindow - time.Minute)
	f := &deleteFailingFiler{Filer: local}
	second := newTestLocker(t, f)
	second.ReleasedLocksPath = released
	require.ErrorContains(t, second.Lock(ctx, false), "deploy lock acquired by tester")
	assert.Equal(t, 0, f.deletes)
}

func TestUnlockFailsWhenLockFileIsGone(t *testing.T) {
	ctx := t.Context()
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	locker := newTestLocker(t, local)
	require.NoError(t, locker.Lock(ctx, false))
	require.NoError(t, local.Delete(ctx, LockFileName))

	err = locker.Unlock(ctx)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestUnlockAllowsLockFileNotExist(t *testing.T) {
	ctx := t.Context()
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	locker := newTestLocker(t, local)
	require.NoError(t, locker.Lock(ctx, false))
	assert.True(t, locker.Active)
	require.NoError(t, local.Delete(ctx, LockFileName))

	require.NoError(t, locker.Unlock(ctx, AllowLockFileNotExist))
	assert.False(t, locker.Active)
}

// The stored lock carries the holder's own state, and after Unlock a locker that was refused takes
// the lock with its state.
func TestLockIsExclusiveUntilUnlocked(t *testing.T) {
	ctx := t.Context()
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	holder := newTestLocker(t, local)
	other := newTestLocker(t, local)

	require.NoError(t, holder.Lock(ctx, false))
	assert.True(t, holder.Active)
	require.ErrorContains(t, other.Lock(ctx, false), "deploy lock acquired by tester")
	assert.False(t, other.Active)

	// Read after the refusal, through the refused locker: the refused attempt left the lock as it was.
	state, err := other.GetActiveLockState(ctx)
	require.NoError(t, err)
	assert.Equal(t, holder.State.ID, state.ID)
	assert.True(t, holder.State.AcquisitionTime.Equal(state.AcquisitionTime))
	assert.NotEqual(t, other.State.ID, state.ID)

	require.NoError(t, holder.Unlock(ctx))
	assert.False(t, holder.Active)
	state, err = other.GetActiveLockState(ctx)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	assert.Nil(t, state)

	require.NoError(t, other.Lock(ctx, false))
	assert.True(t, other.Active)
	state, err = holder.GetActiveLockState(ctx)
	require.NoError(t, err)
	assert.Equal(t, other.State.ID, state.ID)
	assert.True(t, other.State.AcquisitionTime.Equal(state.AcquisitionTime))
}

// Two lockers for the same user and directory, as two deploys by one user create, must not share an
// ID: the holder check tells them apart only by ID.
func TestCreateLockerGivesEachLockerItsOwnID(t *testing.T) {
	// CreateLocker sends no request, but building the client probes the host for its config; with no
	// server there, that probe waits out the SDK's retries.
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	first, err := CreateLocker("tester", "/Workspace/state", w)
	require.NoError(t, err)
	second, err := CreateLocker("tester", "/Workspace/state", w)
	require.NoError(t, err)

	assert.NotEqual(t, first.State.ID, second.State.ID)
	assert.False(t, first.Active)
	assert.Equal(t, "tester", second.State.User)
}

func TestDeleteLockOnceSendsTheDeleteOnce(t *testing.T) {
	// A repeat after a 504 could remove a lock another deployer wrote after the first attempt
	// removed the stale one.
	server := testserver.New(t)
	deletes := 0
	server.Handle("POST", "/api/2.0/workspace/delete", func(req testserver.Request) any {
		deletes++
		return testserver.Response{StatusCode: 504, Body: "upstream request timeout"}
	})
	cfg := &databricks.Config{Host: server.URL, Token: "token"}
	// As the CLI's clients have it.
	httptransport.RetryReads((*config.Config)(cfg))
	w, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)

	deleteOnce, err := newDeleteLockOnce(w, "/a/deploy.lock")
	require.NoError(t, err)
	err = deleteOnce(env.Set(t.Context(), retry.IntervalMsVariable, "1"))
	require.Error(t, err)
	assert.Equal(t, 1, deletes)
}

// unlockServer returns a client whose lock deletes are answered by onDelete.
func unlockServer(t *testing.T, onDelete func(req testserver.Request) any) *databricks.WorkspaceClient {
	server := testserver.New(t)
	server.Handle("POST", "/api/2.0/workspace/delete", onDelete)
	testserver.AddDefaultHandlers(server)
	cfg := &databricks.Config{Host: server.URL, Token: "token"}
	// As the CLI's clients have it.
	httptransport.RetryReads((*config.Config)(cfg))
	w, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	return w
}

// A release whose delete keeps failing without being applied leaves our lock in place, so Unlock
// fails: the next command must know the delete may still land.
func TestUnlockFailsWhenTheDeleteKeepsFailing(t *testing.T) {
	deletes := 0
	w := unlockServer(t, func(testserver.Request) any {
		deletes++
		return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "boom"}}
	})
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	l, err := CreateLocker("tester", "/Workspace/state", w)
	require.NoError(t, err)
	require.NoError(t, l.Lock(ctx, false))

	err = l.Unlock(ctx)
	require.Error(t, err)
	assert.Equal(t, 1+retry.MaxRetries, deletes)
	assert.NoError(t, l.AssertLockHeld(ctx), "the lock is still ours")
}

// A release whose delete was applied but every attempt of which is answered with a 5xx succeeds
// once the lock is read back gone.
func TestUnlockSucceedsWhenTheFailedDeleteLanded(t *testing.T) {
	deletes := 0
	w := unlockServer(t, func(req testserver.Request) any {
		deletes++
		var body struct {
			Path string `json:"path"`
		}
		require.NoError(t, json.Unmarshal(req.Body, &body))
		req.Workspace.WorkspaceDelete(body.Path, false)
		return testserver.Response{StatusCode: 504, Body: "upstream request timeout"}
	})
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	l, err := CreateLocker("tester", "/Workspace/state", w)
	require.NoError(t, err)
	require.NoError(t, l.Lock(ctx, false))

	require.NoError(t, l.Unlock(ctx))
	assert.Equal(t, 1+retry.MaxRetries, deletes)
	assert.False(t, l.Active)
}

// failingReadFiler fails every Read, standing in for a lock-file read that timed out.
type failingReadFiler struct {
	filer.Filer
	err error
}

func (f failingReadFiler) Read(context.Context, string) (io.ReadCloser, error) {
	return nil, f.err
}

func TestUnlockReportsMissingLockAsNotHeld(t *testing.T) {
	l := &Locker{
		filer:  filer.NewFakeFiler(map[string]fakefs.FileInfo{}),
		Active: true,
		State:  &LockState{ID: uuid.New()},
	}
	err := l.Unlock(t.Context())
	assert.ErrorContains(t, err, "unlock called when lock is not held: no active lock on target dir")
}

func TestUnlockReportsReadFailureAsCheckFailure(t *testing.T) {
	readErr := errors.New(`Get "https://example.com/api/2.0/workspace/export": request timed out after 1m30s of inactivity`)
	l := &Locker{
		filer:  failingReadFiler{Filer: filer.NewFakeFiler(map[string]fakefs.FileInfo{LockFileName: {}}), err: readErr},
		Active: true,
		State:  &LockState{ID: uuid.New()},
	}
	err := l.Unlock(t.Context())
	assert.ErrorIs(t, err, readErr)
	assert.ErrorContains(t, err, "deploy lock not released: failed to check that this deployment still holds it")
	assert.NotContains(t, err.Error(), "not held")
}

func TestUnlockReportsLockHeldByAnotherDeployerAsNotHeld(t *testing.T) {
	for _, tc := range []struct {
		name     string
		isForced bool
		message  string
	}{
		{
			name:    "normal",
			message: "unlock called when lock is not held: deploy lock acquired by other@example.com",
		},
		{
			name:     "forced",
			isForced: true,
			message:  "unlock called when lock is not held: deploy lock force-acquired by other@example.com",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, err := filer.NewLocalClient(t.TempDir())
			require.NoError(t, err)
			ours := newTestLocker(t, local)
			require.NoError(t, ours.Lock(t.Context(), false))

			// Another deployer replaces our lock with theirs.
			other := LockState{ID: uuid.New(), User: "other@example.com", IsForced: tc.isForced}
			body, err := json.Marshal(other)
			require.NoError(t, err)
			require.NoError(t, local.Write(t.Context(), LockFileName, bytes.NewReader(body), filer.OverwriteIfExists))

			err = ours.Unlock(t.Context())
			assert.ErrorContains(t, err, tc.message)
			// Their lock is left in place.
			state, err := ours.GetActiveLockState(t.Context())
			require.NoError(t, err)
			assert.Equal(t, other.ID, state.ID)
		})
	}
}
