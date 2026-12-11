package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNeedsCloudRun(t *testing.T) {
	t.Chdir(t.TempDir())

	writeFile(t, "acceptance/bundle/cloud/script", "")
	writeFile(t, "acceptance/bundle/cloud/test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/cloud/nested-local/script", "")
	writeFile(t, "acceptance/bundle/cloud/nested-local/test.toml", "Cloud = false\n")

	// A directory named script does not make a test, so its files belong to the test above.
	writeFile(t, "acceptance/bundle/cloud/not-a-test/script/input.txt", "")
	writeFile(t, "acceptance/bundle/cloud/not-a-test/test.toml", "Cloud = false\n")

	writeFile(t, "acceptance/bundle/local/script", "")
	writeFile(t, "acceptance/bundle/local/nested-cloud/script", "")
	writeFile(t, "acceptance/bundle/local/nested-cloud/test.toml", "Cloud = true\n")

	writeFile(t, "acceptance/bundle/enabled/test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/enabled/inherits/script", "")
	writeFile(t, "acceptance/bundle/enabled/inherits/test.toml", "Badness = \"sets no Cloud\"\n")
	writeFile(t, "acceptance/bundle/enabled/opted-out/script", "")
	writeFile(t, "acceptance/bundle/enabled/opted-out/test.toml", "Cloud = false\n")

	// The harness goes by test.toml, so an out.test.toml that was not regenerated is ignored.
	writeFile(t, "acceptance/bundle/stale/script", "")
	writeFile(t, "acceptance/bundle/stale/test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/stale/out.test.toml", "Cloud = false\n")

	// The harness matches keys in any case; with two spellings in a file, either can win.
	writeFile(t, "acceptance/bundle/lower-case/script", "")
	writeFile(t, "acceptance/bundle/lower-case/test.toml", "cloud = true\n")
	writeFile(t, "acceptance/bundle/two-spellings/script", "")
	writeFile(t, "acceptance/bundle/two-spellings/test.toml", "Cloud = false\ncloud = true\n")

	writeFile(t, "acceptance/bundle/unparsable/script", "")
	writeFile(t, "acceptance/bundle/unparsable/test.toml", "Cloud = \n")
	writeFile(t, "acceptance/bundle/unparsable/local/script", "")
	writeFile(t, "acceptance/bundle/unparsable/local/test.toml", "Cloud = false\n")

	writeFile(t, "acceptance/bundle/script.prepare", "")
	writeFile(t, "acceptance/bin/helper.py", "")

	tests := []struct {
		name  string
		files []string
		want  bool
	}{
		{
			name:  "file of a cloud test",
			files: []string{"acceptance/bundle/cloud/databricks.yml"},
			want:  true,
		},
		{
			name:  "file in a subdirectory of a cloud test",
			files: []string{"acceptance/bundle/cloud/src/main.py"},
			want:  true,
		},
		{
			name:  "file below a directory named script",
			files: []string{"acceptance/bundle/cloud/not-a-test/input.txt"},
			want:  true,
		},
		{
			name:  "file deleted from a cloud test",
			files: []string{"acceptance/bundle/cloud/deleted.txt"},
			want:  true,
		},
		{
			name:  "cloud test among local-only ones",
			files: []string{"acceptance/bundle/local/output.txt", "acceptance/bundle/cloud/output.txt"},
			want:  true,
		},
		{
			name:  "cloud test nested in a local-only one",
			files: []string{"acceptance/bundle/local/nested-cloud/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml above the test enables the cloud run",
			files: []string{"acceptance/bundle/enabled/inherits/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml enables the cloud run, out.test.toml is stale",
			files: []string{"acceptance/bundle/stale/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml spells Cloud in lower case",
			files: []string{"acceptance/bundle/lower-case/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml spells Cloud in two ways",
			files: []string{"acceptance/bundle/two-spellings/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml that does not parse",
			files: []string{"acceptance/bundle/unparsable/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml above a local-only test does not parse",
			files: []string{"acceptance/bundle/unparsable/local/output.txt"},
			want:  true,
		},
		{
			name:  "invariant config",
			files: []string{"acceptance/bundle/invariant/configs/job.yml.tmpl"},
			want:  true,
		},
		{
			name:  "task that the cloud run runs",
			files: []string{"Taskfile.yml"},
			want:  true,
		},
		{
			name:  "runner of that task",
			files: []string{"tools/testrunner/main.go"},
			want:  true,
		},
		{
			name:  "test harness",
			files: []string{"acceptance/acceptance_test.go"},
			want:  true,
		},
		{
			name:  "package of the test harness",
			files: []string{"acceptance/internal/selection/selection.go"},
			want:  true,
		},
		{
			name:  "test.toml turns off the cloud run that one above it enables",
			files: []string{"acceptance/bundle/enabled/opted-out/output.txt"},
		},
		{
			name:  "file of a local-only test",
			files: []string{"acceptance/bundle/local/output.txt"},
		},
		{
			name:  "local-only test nested in a cloud one",
			files: []string{"acceptance/bundle/cloud/nested-local/output.txt"},
		},
		{
			name:  "file of a deleted test",
			files: []string{"acceptance/bundle/deleted/script", "acceptance/bundle/deleted/test.toml"},
		},
		{
			name:  "files shared by tests",
			files: []string{"acceptance/bundle/script.prepare", "acceptance/bundle/test.toml", "acceptance/bin/helper.py", "acceptance/README.md"},
		},
		{
			name:  "files outside acceptance",
			files: []string{"bundle/config/root.go", "libs/acceptance/script", "tools/testmask/cloud.go"},
		},
		{
			name: "no files",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, NeedsCloudRun(".", tt.files))
		})
	}
}

// isLocalOnly repeats how the harness reads the test.toml files. The harness writes its own
// reading to out.test.toml, so the two must agree for every test in the repository.
func TestIsLocalOnlyAgreesWithTheHarness(t *testing.T) {
	root := filepath.Join("..", "..")
	tests := 0
	var disagree []string

	err := filepath.WalkDir(filepath.Join(root, "acceptance"), func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Name() != "script" {
			return nil
		}

		var generated struct{ Cloud *bool }
		_, err = toml.DecodeFile(filepath.Join(filepath.Dir(file), "out.test.toml"), &generated)
		if errors.Is(err, fs.ErrNotExist) {
			// A new test has no out.test.toml until its first run.
			return nil
		}
		if err != nil {
			return err
		}

		dir, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil {
			return err
		}
		dir = filepath.ToSlash(dir)
		if isLocalOnly(root, dir) != (generated.Cloud == nil || !*generated.Cloud) {
			disagree = append(disagree, dir)
		}
		tests++
		return nil
	})
	require.NoError(t, err)
	assert.NotZero(t, tests)
	assert.Empty(t, disagree, "tests whose test.toml files and out.test.toml disagree on Cloud")
}

// A name the workflow does not look for would skip the cloud run of every pull request.
func TestWorkflowReadsCloudSelectTarget(t *testing.T) {
	workflow, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "push.yml"))
	require.NoError(t, err)

	condition := "contains(fromJSON(needs.testmask.outputs.targets), '" + cloudSelectTarget + "')"
	assert.Contains(t, string(workflow), "&& "+condition, "condition that starts the cloud run")
	assert.Contains(t, string(workflow), "&& !"+condition, "condition that skips the cloud run")
}
