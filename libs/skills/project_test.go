package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// projectFixtureSkills declare project files the way a release manifest does:
// alpha for bundles, beta for App Engine style app.yaml files and gamma for SQL.
var projectFixtureSkills = []Skill{
	{
		Name:         "alpha",
		ProjectFiles: []string{"databricks.yml", "databricks.yaml", "bundle.yml", "bundle.yaml", "resources/*.yml", "resources/*.yaml"},
	},
	{
		Name:         "beta",
		ProjectFiles: []string{"app.yaml", "app.yml", "*/app.yaml", "*/app.yml"},
	},
	{
		Name:         "gamma",
		ProjectFiles: []string{"*.sql", "*/*.sql"},
	},
}

// writeProjectFiles creates each path under dir. A path ending in "/" is a folder.
func writeProjectFiles(t *testing.T, dir string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if strings.HasSuffix(p, "/") {
			require.NoError(t, os.MkdirAll(full, 0o755))
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte("x"), 0o644))
	}
}

func TestScanProject(t *testing.T) {
	for _, tc := range []struct {
		name           string
		skills         []Skill
		files          []string
		wantSkills     []string
		wantDatabricks bool
		wantMust       []string
	}{
		{
			name:           "bundle file in the folder",
			skills:         projectFixtureSkills,
			files:          []string{"databricks.yml"},
			wantSkills:     []string{"alpha"},
			wantDatabricks: true,
			wantMust:       []string{"alpha"},
		},
		{
			name:   "a bundle file one folder down that no glob names is no signal",
			skills: projectFixtureSkills,
			files:  []string{"bundle/databricks.yml"},
		},
		{
			name:           "a nested bundle file that a glob names is a signal",
			skills:         projectFixtureSkills,
			files:          []string{"resources/databricks.yml"},
			wantSkills:     []string{"alpha"},
			wantDatabricks: true,
			wantMust:       []string{"alpha"},
		},
		{
			name:   "bundle file two folders down is not read",
			skills: projectFixtureSkills,
			files:  []string{"a/b/databricks.yml"},
		},
		{
			name:       "app file one folder down matches a glob one level down",
			skills:     projectFixtureSkills,
			files:      []string{"backend/app.yaml"},
			wantSkills: []string{"beta"},
		},
		{
			name:       "app.yaml alone only ranks, as App Engine uses it too",
			skills:     projectFixtureSkills,
			files:      []string{"app.yaml"},
			wantSkills: []string{"beta"},
		},
		{
			name:       "sql alone only ranks, as any SQL project has it",
			skills:     projectFixtureSkills,
			files:      []string{"models/orders.sql", "dbt_project.yml"},
			wantSkills: []string{"gamma"},
		},
		{
			name:       "resources alone only ranks",
			skills:     projectFixtureSkills,
			files:      []string{"resources/job.yml"},
			wantSkills: []string{"alpha"},
		},
		{
			name:           "weak matches join a folder with a bundle file",
			skills:         projectFixtureSkills,
			files:          []string{"databricks.yml", "app.yaml", "x.sql"},
			wantSkills:     []string{"alpha", "beta", "gamma"},
			wantDatabricks: true,
			wantMust:       []string{"alpha", "beta", "gamma"},
		},
		{
			name:           "a .databricks folder makes a Databricks project",
			skills:         projectFixtureSkills,
			files:          []string{".databricks/", "x.sql"},
			wantSkills:     []string{"gamma"},
			wantDatabricks: true,
			wantMust:       []string{"gamma"},
		},
		{
			name:   "hidden and vendored folders are not read",
			skills: projectFixtureSkills,
			files:  []string{".git/databricks.yml", ".venv/app.yaml", "node_modules/x/app.yaml", "__pycache__/a.sql"},
		},
		{
			name:   "no skill declares project files",
			skills: []Skill{{Name: "delta"}},
			files:  []string{"databricks.yml"},
		},
		{
			name:           "a malformed pattern matches nothing and the others still apply",
			skills:         []Skill{{Name: "alpha", ProjectFiles: []string{"[", "databricks.yml"}}},
			files:          []string{"databricks.yml"},
			wantSkills:     []string{"alpha"},
			wantDatabricks: true,
			wantMust:       []string{"alpha"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeProjectFiles(t, dir, tc.files...)
			scan := ScanProject(dir, tc.skills)
			assert.Equal(t, tc.wantSkills, scan.Skills)
			assert.Equal(t, tc.wantDatabricks, scan.Databricks)
			assert.Equal(t, tc.wantMust, scan.MustSkills())
		})
	}
}

// fillerFiles returns n file names that sort before "zz.sql".
func fillerFiles(n int) []string {
	var files []string
	for i := range n {
		files = append(files, fmt.Sprintf("a%04d.txt", i))
	}
	return files
}

// The scan reads at most projectScanMaxEntries entries in name order, so a match
// after that many is not found.
func TestScanProjectStopsAtTheEntryLimit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filler int
		want   []string
	}{
		{
			name:   "last entry read",
			filler: projectScanMaxEntries - 1,
			want:   []string{"gamma"},
		},
		{
			name:   "first entry past the limit not read",
			filler: projectScanMaxEntries,
			want:   nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeProjectFiles(t, dir, fillerFiles(tc.filler)...)
			writeProjectFiles(t, dir, "zz.sql")
			assert.Equal(t, tc.want, ScanProject(dir, projectFixtureSkills).Skills)
		})
	}
}

func TestScanProjectOfAMissingFolderFindsNothing(t *testing.T) {
	scan := ScanProject(filepath.Join(t.TempDir(), "missing"), projectFixtureSkills)
	assert.Empty(t, scan.Skills)
	assert.False(t, scan.Databricks)
}

// A subfolder that sorts before the top-level bundle file and fills the entry
// budget must not hide the bundle file: the files of a folder are read first.
func TestScanProjectReadsTheFilesBeforeTheSubfolders(t *testing.T) {
	dir := t.TempDir()
	var big []string
	for i := range projectScanMaxEntries {
		big = append(big, fmt.Sprintf("a_big/f%04d.txt", i))
	}
	writeProjectFiles(t, dir, big...)
	writeProjectFiles(t, dir, "databricks.yml")

	scan := ScanProject(dir, projectFixtureSkills)
	assert.True(t, scan.Databricks)
	assert.Equal(t, []string{"alpha"}, scan.MustSkills())
}

func TestLocalProjectScan(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "A.", "files": ["SKILL.md"], "project_files": ["databricks.yml"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	project := t.TempDir()
	writeProjectFiles(t, project, "databricks.yml")

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", "")
	assert.Equal(t, []string{"alpha"}, LocalProjectScan(ctx, project).Skills)

	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "0")
	assert.Empty(t, LocalProjectScan(ctx, project).Skills, "hints off reads nothing")
}

// The CLI keeps its own .databricks folder in the home folder, so the home folder
// is no project: its app.yaml ranks a skill but is no Databricks signal. A
// .databricks folder one level down is still a project.
func TestLocalProjectScanOfTheHomeFolder(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"beta": {"version": "1.0.0", "description": "B.", "files": ["SKILL.md"], "project_files": ["app.yaml"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	home := t.TempDir()
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", "")
	ctx = env.Set(ctx, env.HomeEnvVar(), home)

	writeProjectFiles(t, home, ".databricks/", "app.yaml")
	scan := LocalProjectScan(ctx, home)
	assert.Equal(t, []string{"beta"}, scan.Skills)
	assert.False(t, scan.Databricks, "the home folder's .databricks folder is the CLI's own")

	writeProjectFiles(t, home, "proj/.databricks/")
	assert.True(t, LocalProjectScan(ctx, home).Databricks, "a .databricks folder one level down is a project")
}

// A bundle root above the working folder makes the folder part of a Databricks
// project: a scan from src/ finds the bundle's own databricks.yml and the signal.
func TestLocalProjectScanFromASubfolderOfABundle(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "A.", "files": ["SKILL.md"], "project_files": ["databricks.yml"]},
		"beta": {"version": "1.0.0", "description": "B.", "files": ["SKILL.md"], "project_files": ["app.yaml", "*/app.yaml"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	bundle := t.TempDir()
	writeProjectFiles(t, bundle, "databricks.yml", "src/app.yaml", "src/app/app.yaml")

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", "")
	scan := LocalProjectScan(ctx, filepath.Join(bundle, "src"))
	assert.True(t, scan.Databricks)
	assert.Equal(t, []string{"alpha", "beta"}, scan.MustSkills(), "inside a bundle, a weak match may join the MUST line")

	// A working folder below the root's second level still counts its own files.
	deep := LocalProjectScan(ctx, filepath.Join(bundle, "src", "app"))
	assert.Equal(t, []string{"alpha", "beta"}, deep.MustSkills())
}

// DATABRICKS_BUNDLE_ROOT can name the bundle's configuration file: its folder is
// then the root, even when it holds no databricks.yml.
func TestLocalProjectScanWithABundleRootFile(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"beta": {"version": "1.0.0", "description": "B.", "files": ["SKILL.md"], "project_files": ["app.yaml"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	bundle := t.TempDir()
	writeProjectFiles(t, bundle, "custom.json", "app.yaml")

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", filepath.Join(bundle, "custom.json"))
	scan := LocalProjectScan(ctx, t.TempDir())
	assert.True(t, scan.Databricks)
	assert.Equal(t, []string{"beta"}, scan.Skills)
}

// A bundle file in the home folder, or above it, is no Databricks signal for hints:
// the upward search stops below the home folder, and the home folder's own bundle
// files do not count. A bundle file two levels below home still makes a project.
func TestLocalProjectScanIgnoresABundleFileAtOrAboveHome(t *testing.T) {
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "A.", "files": ["SKILL.md"], "project_files": ["databricks.yml"]},
		"beta": {"version": "1.0.0", "description": "B.", "files": ["SKILL.md"], "project_files": ["app.yaml", "*/*/app.yaml"]}}}`
	catalogDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "manifest.json"), []byte(manifest), 0o644))
	home := t.TempDir()
	writeProjectFiles(t, home, "databricks.yml", "a/b/app.yaml")

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", catalogDir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", "")
	ctx = env.WithUserHomeDir(ctx, home)

	project := LocalProjectScan(ctx, filepath.Join(home, "a", "b"))
	assert.False(t, project.Databricks, "the bundle file in the home folder is no signal")
	assert.Empty(t, project.MustSkills())
	assert.Contains(t, project.Skills, "beta", "the weak match still ranks")
	assert.False(t, LocalProjectScan(ctx, home).Databricks, "the home folder is no project")

	writeProjectFiles(t, home, "a/b/databricks.yml")
	bundle := LocalProjectScan(ctx, filepath.Join(home, "a", "b"))
	assert.True(t, bundle.Databricks, "a bundle file below home is a signal")
	assert.Equal(t, []string{"alpha", "beta"}, bundle.MustSkills())
}
