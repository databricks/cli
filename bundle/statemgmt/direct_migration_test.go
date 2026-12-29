package statemgmt

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newMigrationBundle returns a bundle without resources whose local terraform state is tfState,
// and the path of the temporary state Migrate converts it into.
func newMigrationBundle(t *testing.T, ctx context.Context, tfState string) (*bundle.Bundle, string) {
	root := t.TempDir()
	cfg, diags := config.LoadFromBytes(filepath.Join(root, "databricks.yml"), []byte("bundle:\n  name: test\n"))
	require.Empty(t, diags)
	b := &bundle.Bundle{BundleRootPath: root, Config: *cfg}
	b.Config.Bundle.Target = "default"
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	b.SetWorkpaceClient(client)

	_, tfPath := b.StateFilenameTerraform(ctx)
	require.NoError(t, os.MkdirAll(filepath.Dir(tfPath), 0o700))
	require.NoError(t, os.WriteFile(tfPath, []byte(tfState), 0o600))

	_, directPath := b.StateFilenameDirect(ctx)
	return b, filepath.Join(filepath.Dir(directPath), "resources.migrating.json")
}

func migrationContext(t *testing.T, store dstate.WALStore) context.Context {
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, io.Discard, cmdio.TestOptions{}))
	return dstate.WithWALStore(logdiag.InitContext(ctx), store)
}

// TestMigrateRemovesLeftoverWAL checks that a WAL a crashed migration left in the store does not
// block the next one: Migrate removes it from the store before converting.
func TestMigrateRemovesLeftoverWAL(t *testing.T) {
	store := dstate.NewMemoryWALStore()
	ctx := migrationContext(t, store)
	b, tempStatePath := newMigrationBundle(t, ctx, `{"version":4,"serial":3,"lineage":"L","resources":[]}`)
	require.NoError(t, store.WriteFile(tempStatePath+".wal", []byte("left by a crashed migration\n")))

	require.NoError(t, Migrate(ctx, b))
	assert.False(t, dstate.WALExists(ctx, tempStatePath))
	assert.NoFileExists(t, tempStatePath+".wal")
}

// TestMigrateRemovesWALOfFailedConversion checks that a conversion that fails with its WAL still
// open leaves no WAL in the store.
func TestMigrateRemovesWALOfFailedConversion(t *testing.T) {
	store := dstate.NewMemoryWALStore()
	ctx := migrationContext(t, failingAppendsStore{store})
	b, tempStatePath := newMigrationBundle(t, ctx, `{"version":4,"serial":3,"lineage":"L","resources":[
		{"mode":"managed","type":"databricks_job","name":"foo","instances":[{"attributes":{"id":"123"}}]}]}`)

	err := Migrate(ctx, b)
	require.ErrorContains(t, err, "seeding migrated state for resources.jobs.foo")
	assert.False(t, dstate.WALExists(ctx, tempStatePath))
	assert.NoFileExists(t, tempStatePath+".wal")
}

var errAppend = errors.New("append failed")

// failingAppendsStore creates WALs that take the header and fail every later append.
type failingAppendsStore struct{ dstate.WALStore }

func (s failingAppendsStore) Create(path string) (io.WriteCloser, error) {
	w, err := s.WALStore.Create(path)
	if err != nil {
		return nil, err
	}
	return &headerOnlyWriter{WriteCloser: w}, nil
}

type headerOnlyWriter struct {
	io.WriteCloser
	wrote bool
}

func (w *headerOnlyWriter) Write(p []byte) (int, error) {
	if w.wrote {
		return 0, errAppend
	}
	w.wrote = true
	return w.WriteCloser.Write(p)
}
