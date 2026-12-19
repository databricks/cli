package configdiff

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseKeepsMultilineArraysTogether(t *testing.T) {
	config := "Cloud = true\nEnvMatrix.A = [\n  \"1\",\n  \"2\"\n]\nEnvMatrix.B = [\"x\"]\n"
	assert.Equal(t, map[string]string{
		"Cloud":       "Cloud = true\n",
		"EnvMatrix.A": "EnvMatrix.A = [\n  \"1\",\n  \"2\"\n]\n",
		"EnvMatrix.B": "EnvMatrix.B = [\"x\"]\n",
	}, parse(config))
}

func TestReportIsEmptyWithoutChanges(t *testing.T) {
	configs := Configs{"a": "Cloud = true\n"}
	assert.Empty(t, Report(configs, configs))
}

func TestReportShowsEachTestForFewChanges(t *testing.T) {
	base := Configs{
		"bundle/a": "Cloud = true\nLocal = true\n",
		"bundle/b": "Cloud = false\n",
	}
	head := Configs{
		"bundle/a": "Cloud = false\nLocal = true\n",
		"bundle/c": "Cloud = false\n",
	}

	assert.Equal(t, Heading+`

3 tests changed the settings that decide where and how they run (`+"`out.test.toml`"+`): 1 modified, 1 added, 1 removed.

<details><summary><code>TestAccept/bundle/a</code> (modified)</summary>

`+"```diff"+`
-Cloud = true
+Cloud = false
 Local = true
`+"```"+`

</details>

<details><summary><code>TestAccept/bundle/b</code> (removed)</summary>

`+"```diff"+`
-Cloud = false
`+"```"+`

</details>

<details><summary><code>TestAccept/bundle/c</code> (added)</summary>

`+"```diff"+`
+Cloud = false
`+"```"+`

</details>

`, Report(base, head))
}

func TestGroupsAreOnePerChangeWhateverTheRestOfTheConfig(t *testing.T) {
	base := Configs{
		"a": "Cloud = true\n",
		"b": "Cloud = true\nEnvMatrix.X = [\"1\"]\n",
		"c": "Cloud = true\n",
	}
	head := Configs{
		"a": "Cloud = false\nNew = true\n",
		"b": "Cloud = false\nEnvMatrix.X = [\"1\"]\nNew = true\n",
		"c": "Cloud = true\nNew = true\n",
	}

	var got []string
	for _, g := range groups(changes(base, head)) {
		got = append(got, fmt.Sprintf("%s %q -> %q: %v", g.key, g.before, g.after, g.dirs))
	}
	assert.Equal(t, []string{
		`New "" -> "New = true\n": [a b c]`,
		`Cloud "Cloud = true\n" -> "Cloud = false\n": [a b]`,
	}, got)
}

func TestReportGroupsManyChanges(t *testing.T) {
	base := Configs{}
	head := Configs{}
	for i := range 20 {
		dir := fmt.Sprintf("bundle/t%02d", i)
		base[dir] = "Cloud = true\n"
		head[dir] = "Cloud = true\nNew = true\n"
	}
	base["cmd/x"] = "Cloud = true\n"
	head["cmd/x"] = "Cloud = true\n"

	report := Report(base, head)
	assert.Contains(t, report, "<details><summary><b>20 tests</b>: added <code>New = true</code></summary>\n\n"+
		"```\nTestAccept/bundle/{all 20 tests}\n```\n```diff\n+New = true\n```\n")
}

func TestDescribeQuotesOnlyShortValues(t *testing.T) {
	long := "EnvMatrix.X = [\n  \"1\",\n  \"2\",\n  \"3\",\n  \"4\"\n]\n"
	assert.Equal(t, "<code>Cloud = true</code> → <code>Cloud = false</code>",
		describe(&group{key: "Cloud", before: "Cloud = true\n", after: "Cloud = false\n"}))
	assert.Equal(t, "changed <code>EnvMatrix.X</code>",
		describe(&group{key: "EnvMatrix.X", before: "EnvMatrix.X = [\"1\"]\n", after: long}))
	assert.Equal(t, "added <code>EnvMatrix.X</code>", describe(&group{key: "EnvMatrix.X", after: long}))
	assert.Equal(t, "removed <code>GOOS.windows = false</code>",
		describe(&group{key: "GOOS.windows", before: "GOOS.windows = false\n"}))
}

func TestNames(t *testing.T) {
	all := []string{"bundle/a/1", "bundle/a/2", "bundle/a/3", "bundle/b/1", "bundle/b/2", "cmd/x", "cmd/y"}

	tests := []struct {
		dirs     []string
		maxLines int
		want     []string
	}{
		{
			dirs:     []string{"bundle/a/1", "cmd/x"},
			maxLines: 5,
			want:     []string{"TestAccept/bundle/a/1", "TestAccept/cmd/x"},
		},
		{
			dirs:     all,
			maxLines: 1,
			want:     []string{"TestAccept/{all 7 tests}"},
		},
		{
			dirs:     []string{"bundle/a/1", "bundle/a/2", "bundle/a/3", "bundle/b/1", "cmd/x"},
			maxLines: 3,
			want:     []string{"TestAccept/bundle/a/{all 3 tests}", "TestAccept/bundle/b/1", "TestAccept/cmd/x"},
		},
		{
			// A single directory is descended into, as it takes no more lines.
			dirs:     []string{"bundle/a/1", "bundle/a/2"},
			maxLines: 1,
			want:     []string{"TestAccept/bundle/a/{2 of 3 tests}"},
		},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, Names(tt.dirs, all, tt.maxLines), "dirs=%v maxLines=%d", tt.dirs, tt.maxLines)
	}
}

func TestReportFitsInAComment(t *testing.T) {
	base := Configs{}
	head := Configs{}
	for i := range 3000 {
		dir := fmt.Sprintf("t%04d", i)
		base[dir] = fmt.Sprintf("Key%04d = %s\n", i, strings.Repeat("x", 30))
		head[dir] = fmt.Sprintf("Key%04d = %s\n", i, strings.Repeat("y", 30))
	}
	report := Report(base, head)
	assert.LessOrEqual(t, len(report), maxReportSize+100)
	assert.Contains(t, report, "more changes omitted to fit the comment._\n")
}

func TestDumpReportsBadConfigs(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	writeFile(t, "good/script", "")
	writeFile(t, "good/test.toml", "Cloud = true\n")
	writeFile(t, "bad/script", "")
	writeFile(t, "bad/test.toml", "NoSuchSetting = true\n")

	_, err := Dump()
	require.ErrorContains(t, err, "Undecoded key in "+filepath.Join("bad", "test.toml"))

	require.NoError(t, os.Remove("bad/test.toml"))
	configs, err := Dump()
	require.NoError(t, err)
	assert.Equal(t, Configs{"bad": "", "good": "Cloud = true\n"}, configs)
}

func writeFile(t *testing.T, path, contents string) {
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
}

// The workflow finds its earlier comment by the heading, so a renamed heading would leave the
// old comment behind and post a second one.
func TestWorkflowLooksForTheHeading(t *testing.T) {
	contents, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "test-config-report.yml"))
	require.NoError(t, err)
	assert.Contains(t, string(contents), "const HEADING = '"+Heading+"';")
}

func TestNamesMergesADirWithTheDirsUnderIt(t *testing.T) {
	all := []string{"bundle", "bundle-x", "bundle/a"}
	assert.Equal(t, []string{"TestAccept/bundle/{all 2 tests}", "TestAccept/bundle-x"}, Names(all, all, 2))
}
