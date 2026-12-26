package configsync

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSaveFiles_Success(t *testing.T) {
	ctx := t.Context()

	tmpDir := t.TempDir()

	yamlPath := filepath.Join(tmpDir, "subdir", "databricks.yml")
	modifiedContent := `resources:
  jobs:
    test_job:
      name: "Updated Job"
      timeout_seconds: 7200
`

	files := []FileChange{
		{
			Path:            yamlPath,
			OriginalContent: "original content",
			ModifiedContent: modifiedContent,
		},
	}

	err := SaveFiles(ctx, &bundle.Bundle{}, files)
	require.NoError(t, err)

	_, err = os.Stat(yamlPath)
	require.NoError(t, err)

	content, err := os.ReadFile(yamlPath)
	require.NoError(t, err)
	assert.Equal(t, modifiedContent, string(content))

	_, err = os.Stat(filepath.Dir(yamlPath))
	require.NoError(t, err)
}

func TestSaveFiles_MultipleFiles(t *testing.T) {
	ctx := t.Context()

	tmpDir := t.TempDir()

	file1Path := filepath.Join(tmpDir, "file1.yml")
	file2Path := filepath.Join(tmpDir, "subdir", "file2.yml")
	content1 := "content for file 1"
	content2 := "content for file 2"

	files := []FileChange{
		{
			Path:            file1Path,
			OriginalContent: "original 1",
			ModifiedContent: content1,
		},
		{
			Path:            file2Path,
			OriginalContent: "original 2",
			ModifiedContent: content2,
		},
	}

	err := SaveFiles(ctx, &bundle.Bundle{}, files)
	require.NoError(t, err)

	content, err := os.ReadFile(file1Path)
	require.NoError(t, err)
	assert.Equal(t, content1, string(content))

	content, err = os.ReadFile(file2Path)
	require.NoError(t, err)
	assert.Equal(t, content2, string(content))
}

func TestSaveFiles_EmptyList(t *testing.T) {
	ctx := t.Context()

	err := SaveFiles(ctx, &bundle.Bundle{}, []FileChange{})
	require.NoError(t, err)
}

func TestSaveFiles_SelectedConfigFileSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "configs", "real.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(target, []byte("{}"), 0o644))
	link := filepath.Join(dir, "custom.json")
	if err := os.Symlink(filepath.Join("configs", "real.json"), link); err != nil {
		t.Skipf("cannot create a symlink: %s", err)
	}

	b := &bundle.Bundle{SelectedConfigFile: link}
	err := SaveFiles(t.Context(), b, []FileChange{{Path: link, ModifiedContent: `{"a": 1}`}})
	require.NoError(t, err)

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link stays a link")
	content, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, `{"a": 1}`, string(content))
}

func TestWriteResultTextReportsSkippedResources(t *testing.T) {
	skipped := []SkippedChange{
		{ResourceKey: "resources.jobs.a", Reason: SkipReasonClusterPolicyNotFound, PolicyID: "p1"},
		{ResourceKey: "resources.jobs.b", Reason: SkipReasonClusterPolicyPermissionDenied, PolicyID: "p2", Error: "denied"},
		{ResourceKey: "resources.jobs.c", Reason: SkipReasonClusterPolicyReadFailed, PolicyID: "p3", Error: "boom"},
		{ResourceKey: "resources.jobs.d", Reason: SkipReasonConfigOnlyFields},
	}
	var out strings.Builder
	require.NoError(t, WriteResult(&out, false, &Stats{}, nil, nil, skipped, nil))
	assert.Equal(t, `Sync is incomplete: some remote changes were skipped.
Left resources.jobs.a unchanged: cluster policy p1 was not found.
Left resources.jobs.b unchanged: no permission to read cluster policy p2.
Left resources.jobs.c unchanged: cluster policy p3 could not be read: boom
Left some changes to resources.jobs.d unapplied: replacing them as a whole would drop fields only the config sets.
No changes could be synced.
`, out.String())

	out.Reset()
	require.NoError(t, WriteResult(&out, true, &Stats{}, nil, nil, skipped[:1], nil))
	assert.Contains(t, out.String(), `"status": "partial"`)
	assert.Contains(t, out.String(), `"reason": "cluster_policy_not_found"`)
	assert.NotContains(t, out.String(), `"error"`)

	out.Reset()
	require.NoError(t, WriteResult(&out, true, &Stats{}, nil, nil, skipped[3:], nil))
	assert.Contains(t, out.String(), `"status": "partial"`)
	assert.Contains(t, out.String(), `"reason": "config_only_fields"`)

	// The changes left unapplied are still listed, so the fields to fix can be found.
	out.Reset()
	changes := Changes{"resources.jobs.d": {"triggers": {Operation: OperationSkip, Reason: errConfigOnlyFields.Error()}}}
	require.NoError(t, WriteResult(&out, false, &Stats{}, nil, changes, skipped[3:], nil))
	assert.Equal(t, `Sync is incomplete: some remote changes were skipped.
Left some changes to resources.jobs.d unapplied: replacing them as a whole would drop fields only the config sets.
No changes could be synced.
Detected changes in 1 resource(s):

Resource: resources.jobs.d
  triggers: skip (replacing it as a whole would drop fields only the config sets)


`, out.String())
}

// The workspace UI branches on the payload, never on the exit code: a YAML edit that fails is
// reported there, and only text mode fails the command. The category is the one the command
// sets for an ApplyChangesToYAML error, wrapped as the command wraps it.
func TestWriteResultReportsAFailedYAMLEditInThePayload(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("databricks.yml", []byte("tasks:\n  - a\n"), 0o644))
	_, applyErr := ApplyChangesToYAML(t.Context(), nil, []FieldChange{{
		FilePath:  "databricks.yml",
		WritePath: "tasks[2]",
		Change:    &ConfigChangeDesc{Operation: OperationAdd, Value: "b"},
	}})
	require.Error(t, applyErr)
	err := fmt.Errorf("failed to generate YAML files: %w", applyErr)
	stats := &Stats{ErrorCategory: protos.BundleConfigRemoteSyncErrorCategoryYamlApplyFailed}

	var out strings.Builder
	require.NoError(t, WriteResult(&out, true, stats, nil, nil, nil, err))
	assert.JSONEq(t, `{
		"status": "failed",
		"error": "failed to generate YAML files: failed to apply change to file databricks.yml for a field tasks[2]: failed to apply change: op add tasks[2]: add index key out of bounds (idx 2, len 1)",
		"errorCode": "YAML_APPLY_FAILED",
		"files": null,
		"changes": {}
	}`, out.String())

	out.Reset()
	assert.ErrorIs(t, WriteResult(&out, false, stats, nil, nil, nil, err), err)
}
