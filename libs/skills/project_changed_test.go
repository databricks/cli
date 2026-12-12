package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// touchProjectFile writes rel under dir and sets its modification time to when.
func touchProjectFile(t *testing.T, dir, rel string, when time.Time) {
	t.Helper()
	writeProjectFiles(t, dir, rel)
	full := filepath.Join(dir, filepath.FromSlash(rel))
	require.NoError(t, os.Chtimes(full, when, when))
}

// changedNames formats each change as "path (skill)", in order.
func changedNames(changed []ChangedFile) []string {
	var out []string
	for _, c := range changed {
		out = append(out, fmt.Sprintf("%s (%s)", c.Path, c.Skill))
	}
	return out
}

func TestScanProjectChanged(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name  string
		files map[string]time.Duration
		since time.Time
		want  []string
	}{
		{
			name:  "a matching file changed after since is a change",
			files: map[string]time.Duration{"databricks.yml": -30 * time.Minute},
			since: now.Add(-time.Hour),
			want:  []string{"databricks.yml (alpha)"},
		},
		{
			name:  "a matching file older than since is no change",
			files: map[string]time.Duration{"databricks.yml": -2 * time.Hour},
			since: now.Add(-time.Hour),
		},
		{
			name: "the newest change comes first",
			files: map[string]time.Duration{
				"app.yaml":       -20 * time.Minute,
				"databricks.yml": -10 * time.Minute,
			},
			since: now.Add(-time.Hour),
			want:  []string{"databricks.yml (alpha)", "app.yaml (beta)"},
		},
		{
			name:  "a file that matches no skill is no change",
			files: map[string]time.Duration{"README.md": -10 * time.Minute},
			since: now.Add(-time.Hour),
		},
		{
			name:  "a zero since reports no change",
			files: map[string]time.Duration{"databricks.yml": -10 * time.Minute},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, offset := range tc.files {
				touchProjectFile(t, dir, rel, now.Add(offset))
			}
			assert.Equal(t, tc.want, changedNames(ScanProject(dir, projectFixtureSkills, tc.since).Changed))
		})
	}
}

// The first file that matches a skill is the folder's own file, read before a
// subfolder's, so a bundle names databricks.yml rather than a resource file.
func TestScanProjectFirstFile(t *testing.T) {
	dir := t.TempDir()
	writeProjectFiles(t, dir, "resources/jobs.yml", "databricks.yml")
	assert.Equal(t, "databricks.yml", ScanProject(dir, projectFixtureSkills, time.Time{}).Files["alpha"])

	only := t.TempDir()
	writeProjectFiles(t, only, "resources/jobs.yml")
	assert.Equal(t, "resources/jobs.yml", ScanProject(only, projectFixtureSkills, time.Time{}).Files["alpha"])
}

// A change names a skill only in a Databricks project, as a MUST line does: an
// app.yaml beside no bundle is no change, but one inside a bundle is.
func TestLocalProjectScanChanged(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "A.", "files": ["SKILL.md"], "project_files": ["databricks.yml"]},
		"beta": {"version": "1.0.0", "description": "B.", "files": ["SKILL.md"], "project_files": ["app.yaml"]}}}`
	now := time.Now()
	for _, tc := range []struct {
		name  string
		files map[string]time.Duration
		want  []string
	}{
		{
			name:  "a bundle file changed names its skill",
			files: map[string]time.Duration{"databricks.yml": -10 * time.Minute},
			want:  []string{"databricks.yml (alpha)"},
		},
		{
			name:  "an app.yaml beside no bundle is no change",
			files: map[string]time.Duration{"app.yaml": -10 * time.Minute},
		},
		{
			name: "an app.yaml inside a bundle is a change",
			files: map[string]time.Duration{
				"databricks.yml": -10 * time.Minute,
				"app.yaml":       -20 * time.Minute,
			},
			want: []string{"databricks.yml (alpha)", "app.yaml (beta)"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalogDir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
			project := t.TempDir()
			for rel, offset := range tc.files {
				touchProjectFile(t, project, rel, now.Add(offset))
			}
			ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
			ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", "")
			assert.Equal(t, tc.want, changedNames(LocalProjectScan(ctx, project, now.Add(-time.Hour)).Changed))
		})
	}
}

// A working folder below the root's second level reports its own changes, with
// paths relative to the bundle root, as the root's files are.
func TestLocalProjectScanChangedInASubfolder(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "A.", "files": ["SKILL.md"], "project_files": ["databricks.yml"]},
		"gamma": {"version": "1.0.0", "description": "C.", "files": ["SKILL.md"], "project_files": ["*.sql"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	bundle := t.TempDir()
	touchProjectFile(t, bundle, "databricks.yml", time.Now().Add(-2*time.Hour))
	cwd := filepath.Join(bundle, "a", "b")
	touchProjectFile(t, cwd, "c.sql", time.Now().Add(-10*time.Minute))

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", "")
	scan := LocalProjectScan(ctx, cwd, time.Now().Add(-time.Hour))
	assert.Equal(t, []string{"a/b/c.sql (gamma)"}, changedNames(scan.Changed))
	assert.Equal(t, "a/b/c.sql", scan.Files["gamma"])
}

// A relative DATABRICKS_BUNDLE_ROOT still lets the working folder's own changes
// count, with paths relative to the bundle root.
func TestLocalProjectScanWithARelativeBundleRoot(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "A.", "files": ["SKILL.md"], "project_files": ["databricks.yml"]},
		"gamma": {"version": "1.0.0", "description": "C.", "files": ["SKILL.md"], "project_files": ["*.sql"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	bundle := t.TempDir()
	touchProjectFile(t, bundle, "databricks.yml", time.Now().Add(-2*time.Hour))
	cwd := filepath.Join(bundle, "a", "b")
	touchProjectFile(t, cwd, "c.sql", time.Now().Add(-10*time.Minute))
	t.Chdir(cwd)

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", filepath.Join("..", ".."))
	scan := LocalProjectScan(ctx, cwd, time.Now().Add(-time.Hour))
	assert.Equal(t, []string{"a/b/c.sql (gamma)"}, changedNames(scan.Changed))
}

// A working folder outside DATABRICKS_BUNDLE_ROOT is no part of that project: its own
// changes are not merged in.
func TestLocalProjectScanIgnoresAFolderOutsideTheRoot(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "A.", "files": ["SKILL.md"], "project_files": ["databricks.yml"]},
		"gamma": {"version": "1.0.0", "description": "C.", "files": ["SKILL.md"], "project_files": ["*.sql"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	bundle := t.TempDir()
	touchProjectFile(t, bundle, "databricks.yml", time.Now().Add(-2*time.Hour))
	other := t.TempDir()
	touchProjectFile(t, other, "c.sql", time.Now().Add(-10*time.Minute))
	t.Chdir(other)

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", bundle)
	scan := LocalProjectScan(ctx, other, time.Now().Add(-time.Hour))
	assert.Empty(t, changedNames(scan.Changed))
	assert.NotContains(t, scan.Files, "gamma")
}
