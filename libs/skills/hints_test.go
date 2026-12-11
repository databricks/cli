package skills

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteGroupHint(t *testing.T) {
	const dir = "testdata/release"
	const footer = "\nCoding agents: read the skills for this command group before you use it.\n" +
		"  databricks skills read alpha\n"
	cases := []struct {
		name  string
		hints string
		dir   string
		group string
		want  string
	}{
		{name: "hints off", hints: "0", dir: dir, group: "jobs"},
		{name: "no source", hints: "1", dir: "", group: "jobs"},
		{name: "unmapped group", hints: "1", dir: dir, group: "fs"},
		{name: "mapped group", hints: "1", dir: dir, group: "jobs", want: footer},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", c.dir)
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", c.hints)

			var buf bytes.Buffer
			WriteGroupHint(ctx, &buf, c.group)
			assert.Equal(t, c.want, buf.String())
		})
	}
}

func TestWriteAgentHelpHint(t *testing.T) {
	const dir = "testdata/release"
	const footer = "\nCoding agents: read the skills for this command group before you use it.\n" +
		"  databricks skills read alpha\n"
	const fallback = "\n" + AgentHelpFallback + "\n"
	cases := []struct {
		name  string
		hints string
		dir   string
		group string
		want  string
	}{
		{
			name:  "hints off",
			hints: "0",
			dir:   dir,
			group: "fs",
		},
		{
			name:  "no source",
			hints: "1",
			group: "jobs",
			want:  fallback,
		},
		{
			name:  "unmapped group",
			hints: "1",
			dir:   dir,
			group: "fs",
			want:  fallback,
		},
		{
			name:  "mapped group",
			hints: "1",
			dir:   dir,
			group: "jobs",
			want:  footer,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", c.dir)
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", c.hints)

			var buf bytes.Buffer
			WriteAgentHelpHint(ctx, &buf, c.group)
			assert.Equal(t, c.want, buf.String())
		})
	}
}

func TestInSkillsGroup(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{
			name: "the group",
			path: "skills",
			want: true,
		},
		{
			name: "a subcommand",
			path: "skills list",
			want: true,
		},
		{
			name: "a name that only starts with skills",
			path: "skillsfoo",
		},
		{
			name: "another group",
			path: "fs",
		},
		{
			name: "the root",
			path: "databricks",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, InSkillsGroup(c.path))
		})
	}
}

func TestWriteGroupHintLeavesOutSkillNameTheInstallerRejects(t *testing.T) {
	dir := t.TempDir()
	const manifest = `{"version": "1.0.0", "skills": {
		"-foo": {"version": "1.0.0", "description": "A skill whose name starts with a hyphen.", "files": ["SKILL.md"], "commands": ["jobs"]},
		"alpha": {"version": "1.0.0", "description": "A valid skill.", "files": ["SKILL.md"], "commands": ["jobs"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))

	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")

	var buf bytes.Buffer
	WriteGroupHint(ctx, &buf, "jobs")
	require.Equal(t, "\nCoding agents: read the skills for this command group before you use it.\n"+
		"  databricks skills read alpha\n", buf.String())
}

// With the preview unset, a non-empty bundled copy must not produce a footer,
// even when hints are forced on.
func TestHintsStayOffWithoutPreviewDespiteBundledCopy(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", "")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")

	assert.Nil(t, CommandSkills(ctx, "jobs"))
	var buf bytes.Buffer
	WriteGroupHint(ctx, &buf, "jobs")
	assert.Empty(t, buf.String())
}

// With the preview and hints on, a non-empty bundled copy produces the footer.
func TestHintsShowForBundledCopyWithPreviewOn(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", "")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")

	var buf bytes.Buffer
	WriteGroupHint(ctx, &buf, "jobs")
	assert.Contains(t, buf.String(), "databricks skills read alpha")
}

func TestCommandSkillsResolvesTheClosestMappedPath(t *testing.T) {
	dir := t.TempDir()
	const manifest = `{"version": "1.0.0", "skills": {
		"dabs": {"version": "1.0.0", "description": "Bundles.", "files": ["SKILL.md"], "commands": ["bundle"]},
		"dabs-deploy": {"version": "1.0.0", "description": "Deployments.", "files": ["SKILL.md"], "commands": ["bundle deployment"]},
		"jobs-a": {"version": "1.0.0", "description": "Jobs.", "files": ["SKILL.md"], "commands": ["jobs"]},
		"jobs-b": {"version": "1.0.0", "description": "More jobs.", "files": ["SKILL.md"], "commands": ["jobs", "bundle run"]}
	}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))

	cases := []struct {
		name  string
		hints string
		path  string
		want  []string
	}{
		{
			name:  "mapped group",
			hints: "1",
			path:  "bundle",
			want:  []string{"dabs"},
		},
		{
			name:  "leaf inherits its group",
			hints: "1",
			path:  "bundle validate",
			want:  []string{"dabs"},
		},
		{
			name:  "deeper leaf inherits the nearest mapped ancestor",
			hints: "1",
			path:  "bundle generate app",
			want:  []string{"dabs"},
		},
		{
			name:  "more specific group wins over its parent",
			hints: "1",
			path:  "bundle deployment",
			want:  []string{"dabs-deploy"},
		},
		{
			name:  "leaf under a more specific group",
			hints: "1",
			path:  "bundle deployment bind",
			want:  []string{"dabs-deploy"},
		},
		{
			name:  "a more specific mapping does not leak to a sibling",
			hints: "1",
			path:  "bundle run",
			want:  []string{"jobs-b"},
		},
		{
			name:  "every skill mapped to the path",
			hints: "1",
			path:  "jobs list",
			want:  []string{"jobs-a", "jobs-b"},
		},
		{
			name:  "unmapped group",
			hints: "1",
			path:  "auth",
		},
		{
			name:  "unmapped leaf of an unmapped group",
			hints: "1",
			path:  "auth profiles",
		},
		{
			name:  "a path is not matched by a shared prefix of words",
			hints: "1",
			path:  "bundles validate",
		},
		{
			name:  "hints off",
			hints: "0",
			path:  "bundle validate",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir)
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", c.hints)
			assert.ElementsMatch(t, c.want, CommandSkills(ctx, c.path))
		})
	}
}

func TestCommandSkillsWithoutPreviewOrSource(t *testing.T) {
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", "testdata/release")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	assert.Nil(t, CommandSkills(ctx, "jobs list"), "preview unset")

	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", "")
	assert.Nil(t, CommandSkills(ctx, "jobs list"), "no source")
}

func TestGroupPath(t *testing.T) {
	assert.Equal(t, "bundle deploy", GroupPath("databricks bundle deploy", "databricks"))
	assert.Equal(t, "bundle", GroupPath("pipelines bundle", "pipelines"))
}

func TestTeaserOf(t *testing.T) {
	assert.Empty(t, teaserOf("", teaserMaxLen))
	assert.Equal(t, "Short one.", teaserOf("  Short\n one. ", teaserMaxLen))
	long := strings.Repeat("word ", 40)
	got := teaserOf(long, teaserMaxLen)
	assert.LessOrEqual(t, len([]rune(got)), teaserMaxLen)
	assert.True(t, strings.HasSuffix(got, "word..."), got)
	// One word longer than the limit is cut mid-word.
	assert.Equal(t, strings.Repeat("x", teaserMaxLen-3)+"...", teaserOf(strings.Repeat("x", 200), teaserMaxLen))
	assert.Empty(t, teaserOf("text", 3), "a limit too short for any text gives nothing")
}

func TestSkillTeasersFor(t *testing.T) {
	dir := t.TempDir()
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "Alpha skill\nfor jobs.", "files": ["SKILL.md"], "commands": ["jobs"]},
		"beta": {"version": "1.0.0", "description": "", "files": ["SKILL.md"], "commands": ["jobs"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)

	// The order of the names is kept, and a name the catalog does not list is left out.
	assert.Equal(t, []SkillTeaser{{Name: "beta"}, {Name: "alpha", Teaser: "Alpha skill for jobs."}},
		SkillTeasersFor(ctx, []string{"beta", "ghost", "alpha"}))
	assert.Nil(t, SkillTeasersFor(ctx, []string{"ghost"}))
}

func TestFormatSkillRead(t *testing.T) {
	assert.Equal(t, "databricks skills read alpha", FormatSkillRead(SkillTeaser{Name: "alpha"}))
	assert.Equal(t, "databricks skills read alpha (Alpha skill.)", FormatSkillRead(SkillTeaser{Name: "alpha", Teaser: "Alpha skill."}))
}

func TestCompactCatalog(t *testing.T) {
	dir := t.TempDir()
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "Alpha skill\nfor jobs.", "files": ["SKILL.md"], "commands": ["jobs", "pipelines"]},
		"beta": {"version": "1.0.0", "description": "", "files": ["SKILL.md"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)

	assert.Equal(t, compactCatalogHeader+"\n"+
		"  alpha — Alpha skill for jobs. (commands: jobs, pipelines)\n"+
		"  beta", CompactCatalog(ctx))

	off := env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "0")
	assert.Empty(t, CompactCatalog(off), "hints off")
}

func TestCompactCatalogCapsBytesAndKeepsEveryName(t *testing.T) {
	dir := t.TempDir()
	var entries []string
	for i := range 100 {
		entries = append(entries, fmt.Sprintf(`"skill-%03d": {"version": "1.0.0", "description": "%s", "files": ["SKILL.md"], "commands": ["g%d"]}`,
			i, strings.Repeat("long words here ", 20), i))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version": "1.0.0", "skills": {`+strings.Join(entries, ",")+`}}`), 0o644))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)

	got := CompactCatalog(ctx)
	assert.LessOrEqual(t, len(got), compactCatalogMaxBytes)
	lines := strings.Split(got, "\n")
	require.Len(t, lines, 101, "every name is kept")
	assert.Equal(t, compactCatalogHeader, lines[0])
	assert.True(t, strings.HasPrefix(lines[1], "  skill-000"), lines[1])
	assert.Contains(t, lines[1], "...", "the teasers are cut to fit")

	// Names alone longer than the cap are all kept, with no teasers.
	var long []string
	for i := range 100 {
		long = append(long, fmt.Sprintf(`"%s%03d": {"version": "1.0.0", "description": "Ignored.", "files": ["SKILL.md"]}`, strings.Repeat("n", 50), i))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version": "1.0.0", "skills": {`+strings.Join(long, ",")+`}}`), 0o644))
	got = CompactCatalog(ctx)
	assert.Len(t, strings.Split(got, "\n"), 101)
	assert.NotContains(t, got, "—")
}
