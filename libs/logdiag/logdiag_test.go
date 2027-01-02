package logdiag_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/safeerr"
	"github.com/stretchr/testify/assert"
)

func TestIsolatedContext(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)

	isolated := logdiag.IsolatedContext(ctx)
	logdiag.SetCollect(isolated, true)
	logdiag.LogError(isolated, errors.New("inner failure"))

	assert.True(t, logdiag.HasError(isolated))
	assert.Len(t, logdiag.FlushCollected(isolated), 1)

	assert.False(t, logdiag.HasError(ctx))
	assert.Empty(t, logdiag.FlushCollected(ctx))
}

func TestGetFirstErrorSafe(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	assert.Empty(t, logdiag.GetFirstErrorSafe(ctx))

	// Warnings don't count, and the first error wins, matching GetFirstErrorSummary.
	logdiag.LogDiag(ctx, diag.Warningf("warning %s", "x")[0])
	logdiag.LogError(ctx, safeerr.Errorf("cannot reach %s", "my_secret"))
	logdiag.LogError(ctx, safeerr.New("second"))

	assert.Equal(t, "cannot reach my_secret", logdiag.GetFirstErrorSummary(ctx))
	assert.Equal(t, "cannot reach %s", logdiag.GetFirstErrorSafe(ctx))
}

func TestLogDiagRecordsFirstErrorLocation(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	root := t.TempDir()
	logdiag.SetRoot(ctx, root)
	logdiag.LogDiag(ctx, diag.Diagnostic{Severity: diag.Warning, Summary: "warning", Locations: []diag.Location{{File: filepath.Join(root, "w.yml"), Line: 9}}})
	logdiag.LogDiag(ctx, diag.Diagnostic{Severity: diag.Error, Summary: "first", Locations: []diag.Location{{File: filepath.Join(root, "sub", "a.yml"), Line: 1, Column: 2}}})
	logdiag.LogDiag(ctx, diag.Diagnostic{Severity: diag.Error, Summary: "second", Locations: []diag.Location{{File: filepath.Join(root, "b.yml"), Line: 3}}})

	data := logdiag.Copy(ctx)
	assert.Equal(t, 2, data.Errors)
	assert.Equal(t, "first", data.FirstErrorSummary)
	// Relative to the root with forward slashes, as the text diagnostics print it.
	assert.Equal(t, diag.Location{File: "sub/a.yml", Line: 1, Column: 2}, data.FirstErrorLocation)
}
