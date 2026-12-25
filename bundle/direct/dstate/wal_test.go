package dstate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// forEachWALStore runs f with the file store and with a memory store, each with a context that
// carries it the way production code and the invariant tests get one.
func forEachWALStore(t *testing.T, f func(t *testing.T, ctx context.Context, store WALStore)) {
	t.Run("file", func(t *testing.T) {
		f(t, t.Context(), fileWALStore{})
	})
	t.Run("memory", func(t *testing.T) {
		store := NewMemoryWALStore()
		f(t, WithWALStore(t.Context(), store), store)
	})
}

func writeStoreFile(t *testing.T, store WALStore, path, content string) {
	t.Helper()
	w, err := store.Create(path)
	require.NoError(t, err)
	_, err = io.WriteString(w, content)
	require.NoError(t, err)
	require.NoError(t, w.Close())
}

func readStoreFile(t *testing.T, store WALStore, path string) string {
	t.Helper()
	r, err := store.Open(path)
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(data)
}

func storeHas(t *testing.T, store WALStore, path string) bool {
	t.Helper()
	exists, err := store.Exists(path)
	require.NoError(t, err)
	return exists
}

func TestWALStoreLifecycle(t *testing.T) {
	forEachWALStore(t, func(t *testing.T, _ context.Context, store WALStore) {
		path := filepath.Join(t.TempDir(), "sub", "resources.json.wal")
		assert.False(t, storeHas(t, store, path))

		_, err := store.Open(path)
		assert.ErrorIs(t, err, fs.ErrNotExist)
		assert.ErrorIs(t, store.Remove(path), fs.ErrNotExist)

		// Create makes the missing parent directory, as the state directory may not exist yet.
		w, err := store.Create(path)
		require.NoError(t, err)
		assert.True(t, storeHas(t, store, path))
		_, err = io.WriteString(w, "a\n")
		require.NoError(t, err)
		_, err = io.WriteString(w, "b\n")
		require.NoError(t, err)
		assert.Equal(t, "a\nb\n", readStoreFile(t, store, path))
		require.NoError(t, w.Close())
		_, err = io.WriteString(w, "c\n")
		assert.ErrorIs(t, err, os.ErrClosed)

		_, err = store.Create(path)
		assert.ErrorIs(t, err, fs.ErrExist)
		assert.ErrorContains(t, err, "failed to open WAL file "+path+": ")
		assert.Equal(t, "a\nb\n", readStoreFile(t, store, path))

		require.NoError(t, store.WriteFile(path, []byte("x")))
		require.NoError(t, store.WriteFile(path, []byte("y")))
		assert.Equal(t, "y", readStoreFile(t, store, path))

		require.NoError(t, store.Remove(path))
		assert.False(t, storeHas(t, store, path))
		w, err = store.Create(path)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		assert.Empty(t, readStoreFile(t, store, path))
	})
}

func TestWALStoreConcurrentAppends(t *testing.T) {
	forEachWALStore(t, func(t *testing.T, _ context.Context, store WALStore) {
		path := filepath.Join(t.TempDir(), "resources.json.wal")
		w, err := store.Create(path)
		require.NoError(t, err)

		const writers, lines = 8, 100
		var wg sync.WaitGroup
		for i := range writers {
			wg.Go(func() {
				for j := range lines {
					_, err := fmt.Fprintf(w, "writer %d line %d\n", i, j)
					assert.NoError(t, err)
				}
			})
		}
		wg.Wait()
		require.NoError(t, w.Close())

		got := strings.Split(strings.TrimSuffix(readStoreFile(t, store, path), "\n"), "\n")
		assert.Len(t, got, writers*lines)
		seen := map[string]bool{}
		for _, line := range got {
			seen[line] = true
		}
		for i := range writers {
			for j := range lines {
				assert.True(t, seen[fmt.Sprintf("writer %d line %d", i, j)])
			}
		}
	})
}

// TestWALStaysInStore checks that a deploy writes its WAL only to the store on the context, and
// still writes the merged state to the state file.
func TestWALStaysInStore(t *testing.T) {
	forEachWALStore(t, func(t *testing.T, ctx context.Context, store WALStore) {
		path := filepath.Join(t.TempDir(), "resources.json")
		walPath := path + walSuffix

		var db DeploymentState
		require.NoError(t, db.Open(ctx, path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
		require.NoError(t, db.SaveState(ctx, "resources.jobs.a", "1", map[string]string{}, nil))
		wal := readStoreFile(t, store, walPath)
		assert.Contains(t, wal, `"serial":1`)
		assert.Contains(t, wal, `{"k":"resources.jobs.a","v":{"__id__":"1","state":{}}}`)

		_, err := db.Finalize(ctx)
		require.NoError(t, err)
		assert.False(t, storeHas(t, store, walPath))
		assert.FileExists(t, path)
	})
}

// TestWALRecovery covers how Open merges a WAL left behind by an interrupted deploy into the
// state at serial 1, with lineage "L", holding resources.jobs.a.
func TestWALRecovery(t *testing.T) {
	const seed = `{"state_version":3,"cli_version":"0.1.2","lineage":"L","serial":1,"state":{"resources.jobs.a":{"__id__":"1","state":{}}}}`
	header := func(lineage string, serial int) string {
		return fmt.Sprintf(`{"state_version":3,"cli_version":"9.9.9","lineage":%q,"serial":%d}`, lineage, serial) + "\n"
	}
	const setB = `{"k":"resources.jobs.b","v":{"__id__":"2","state":{}}}` + "\n"
	const deleteA = `{"k":"resources.jobs.a"}` + "\n"

	tests := []struct {
		name         string
		wal          string
		withRecovery bool
		wantErr      string
		wantIDs      map[string]string
		wantSerial   int
		wantWAL      bool
		wantCorrupt  string
	}{
		{
			name:         "merges entries",
			wal:          header("L", 2) + setB + deleteA,
			withRecovery: true,
			wantIDs:      map[string]string{"resources.jobs.b": "2"},
			wantSerial:   2,
		},
		{
			name:         "stale WAL is dropped",
			wal:          header("L", 1) + setB,
			withRecovery: true,
			wantIDs:      map[string]string{"resources.jobs.a": "1"},
			wantSerial:   1,
		},
		{
			name:         "corrupted lines are skipped and saved",
			wal:          header("L", 2) + "{not json\n" + setB,
			withRecovery: true,
			wantIDs:      map[string]string{"resources.jobs.a": "1", "resources.jobs.b": "2"},
			wantSerial:   2,
			wantCorrupt:  "{not json",
		},
		{
			name:         "lineage mismatch",
			wal:          header("other", 2) + setB,
			withRecovery: true,
			wantErr:      `WAL recovery failed: WAL lineage ("other") does not match state lineage ("L")`,
			wantWAL:      true,
		},
		{
			name:         "serial ahead",
			wal:          header("L", 3) + setB,
			withRecovery: true,
			wantErr:      "WAL recovery failed: WAL serial (3) is ahead of expected (2), state may be corrupted",
			wantWAL:      true,
		},
		{
			name:         "corrupted header",
			wal:          "{not json\n" + setB,
			withRecovery: true,
			wantErr:      "WAL recovery failed: failed to parse WAL header: ",
			wantWAL:      true,
		},
		{
			name:    "without recovery",
			wal:     header("L", 2) + setB,
			wantErr: "unexpected WAL file found at ",
			wantWAL: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			forEachWALStore(t, func(t *testing.T, ctx context.Context, store WALStore) {
				path := filepath.Join(t.TempDir(), "resources.json")
				walPath := path + walSuffix
				require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))
				writeStoreFile(t, store, walPath, tc.wal)

				var db DeploymentState
				err := db.Open(ctx, path, ReadingFile, WithRecovery(tc.withRecovery), OpenDmsArgs{})
				assert.Equal(t, tc.wantWAL, storeHas(t, store, walPath))
				if tc.wantErr != "" {
					require.ErrorContains(t, err, tc.wantErr)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.wantIDs, db.stateIDs)
				assert.Equal(t, tc.wantSerial, db.Data.Serial)
				if tc.wantCorrupt != "" {
					assert.Equal(t, tc.wantCorrupt, readStoreFile(t, store, walPath+".corrupted"))
				} else {
					assert.False(t, storeHas(t, store, walPath+".corrupted"))
				}
				mustFinalize(t, &db)

				// What was merged is in the state file.
				var reopened DeploymentState
				require.NoError(t, reopened.Open(ctx, path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
				assert.Equal(t, tc.wantIDs, reopened.stateIDs)
				assert.Equal(t, tc.wantSerial, reopened.Data.Serial)
				mustFinalize(t, &reopened)
			})
		})
	}
}

// TestFailedWALHeaderRemovesWAL checks that a WAL whose header could not be written is removed, so
// it does not block later opens.
func TestFailedWALHeaderRemovesWAL(t *testing.T) {
	forEachWALStore(t, func(t *testing.T, ctx context.Context, store WALStore) {
		path := filepath.Join(t.TempDir(), "resources.json")
		var db DeploymentState
		require.NoError(t, db.Open(ctx, path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
		err := db.UpgradeToWrite(WithWALStore(ctx, failingCreateStore{store}))
		require.ErrorContains(t, err, "failed to write WAL header to "+path+walSuffix)
		assert.False(t, storeHas(t, store, path+walSuffix))
	})
}

// failingCreateStore creates files whose writes fail: they are closed already.
type failingCreateStore struct{ WALStore }

func (s failingCreateStore) Create(path string) (io.WriteCloser, error) {
	w, err := s.WALStore.Create(path)
	if err != nil {
		return nil, err
	}
	_ = w.Close()
	return w, nil
}

func TestWALExistsAndRemoveWAL(t *testing.T) {
	forEachWALStore(t, func(t *testing.T, ctx context.Context, store WALStore) {
		path := filepath.Join(t.TempDir(), "resources.json")
		// Removing a WAL that does not exist is not an error.
		RemoveWAL(ctx, path)
		assert.False(t, WALExists(ctx, path))
		writeStoreFile(t, store, path+walSuffix, "x")
		assert.True(t, WALExists(ctx, path))
		RemoveWAL(ctx, path)
		assert.False(t, WALExists(ctx, path))
	})
}

func TestMemoryWALStoreWritesNoFiles(t *testing.T) {
	dir := t.TempDir()
	store := NewMemoryWALStore()
	ctx := WithWALStore(t.Context(), store)
	path := filepath.Join(dir, "resources.json")

	var db DeploymentState
	require.NoError(t, db.Open(ctx, path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	require.NoError(t, db.SaveState(ctx, "resources.jobs.a", "1", map[string]string{}, nil))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
	mustFinalize(t, &db)

	entries, err = os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "resources.json", entries[0].Name())

	var data Database
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &data))
	assert.Equal(t, "1", data.State["resources.jobs.a"].ID)
}
