package autoinstall

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoredOptOut(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
		want  bool
	}{
		{name: "opted out", state: `{"opted_out": true}`, want: true},
		{name: "consented", state: `{"consented": true}`},
		{name: "never answered", state: `{"id": "machine"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			writeStateFile(t, home, tc.state)
			got, err := StoredOptOut(env.WithUserHomeDir(t.Context(), home))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// The hint reads the state on any command, also under sudo with the user's
// HOME, so without a state file it must create nothing there.
func TestStoredOptOutWithoutStateCreatesNothing(t *testing.T) {
	home := t.TempDir()
	got, err := StoredOptOut(env.WithUserHomeDir(t.Context(), home))
	require.NoError(t, err)
	assert.False(t, got)
	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestStoredOptOutUnreadableStateFails(t *testing.T) {
	home := t.TempDir()
	writeStateFile(t, home, "not json")
	_, err := StoredOptOut(env.WithUserHomeDir(t.Context(), home))
	assert.ErrorContains(t, err, "parse ")
}

// Where the lock file cannot be taken (a read-only home, say), the opt-out is
// still read; a lock another process holds is not skipped.
func TestStoredOptOutWithoutLock(t *testing.T) {
	home := t.TempDir()
	writeStateFile(t, home, `{"opted_out": true}`)
	ctx := env.WithUserHomeDir(t.Context(), home)
	orig, origWait := tryLock, stateLockWait
	t.Cleanup(func() { tryLock, stateLockWait = orig, origWait })

	tryLock = func(*os.File) error { return errors.New("no locks here") }
	got, err := StoredOptOut(ctx)
	require.NoError(t, err)
	assert.True(t, got)

	stateLockWait = 0
	tryLock = func(*os.File) error { return errLockHeld }
	_, err = StoredOptOut(ctx)
	assert.ErrorIs(t, err, errLockHeld)
}

// A lock file that cannot be created at all, as in a read-only state
// directory, still lets the opt-out be read.
func TestStoredOptOutInReadOnlyDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to read-only directories")
	}
	home := t.TempDir()
	writeStateFile(t, home, `{"opted_out": true}`)
	dir := filepath.Join(home, ".databricks", "aitools")
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	got, err := StoredOptOut(env.WithUserHomeDir(t.Context(), home))
	require.NoError(t, err)
	assert.True(t, got)
}
