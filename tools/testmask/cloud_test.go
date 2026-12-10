package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSelectsCloudTests(t *testing.T) {
	t.Chdir(t.TempDir())

	writeFile(t, "acceptance/bundle/cloud/script", "")
	writeFile(t, "acceptance/bundle/cloud/out.test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/cloud/nested-local/script", "")
	writeFile(t, "acceptance/bundle/cloud/nested-local/out.test.toml", "Cloud = false\n")

	writeFile(t, "acceptance/bundle/local/script", "")
	writeFile(t, "acceptance/bundle/local/out.test.toml", "Cloud = false\nRunsOnDbr = false\n")
	writeFile(t, "acceptance/bundle/local/nested-cloud/script", "")
	writeFile(t, "acceptance/bundle/local/nested-cloud/out.test.toml", "Cloud = true\n")

	writeFile(t, "acceptance/bundle/local-crlf/script", "")
	writeFile(t, "acceptance/bundle/local-crlf/out.test.toml", "Cloud = false\r\nRunsOnDbr = false\r\n")

	writeFile(t, "acceptance/bundle/unmaterialized/script", "")

	writeFile(t, "acceptance/bundle/other-spelling/script", "")
	writeFile(t, "acceptance/bundle/other-spelling/out.test.toml", "Cloud=false\n")

	// Tests whose out.test.toml was not regenerated after a test.toml enabled the cloud run.
	writeFile(t, "acceptance/bundle/stale/script", "")
	writeFile(t, "acceptance/bundle/stale/test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/stale/out.test.toml", "Cloud = false\n")
	writeFile(t, "acceptance/bundle/enabled/test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/enabled/stale/script", "")
	writeFile(t, "acceptance/bundle/enabled/stale/test.toml", "Badness = \"sets no Cloud\"\n")
	writeFile(t, "acceptance/bundle/enabled/stale/out.test.toml", "Cloud = false\n")

	writeFile(t, "acceptance/bundle/enabled/opted-out/script", "")
	writeFile(t, "acceptance/bundle/enabled/opted-out/test.toml", "Cloud = false\n")
	writeFile(t, "acceptance/bundle/enabled/opted-out/out.test.toml", "Cloud = false\n")

	writeFile(t, "acceptance/bundle/unparsable/script", "")
	writeFile(t, "acceptance/bundle/unparsable/test.toml", "Cloud = \n")
	writeFile(t, "acceptance/bundle/unparsable/out.test.toml", "Cloud = false\n")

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
			name:  "test without out.test.toml",
			files: []string{"acceptance/bundle/unmaterialized/script"},
			want:  true,
		},
		{
			name:  "out.test.toml that spells the setting differently",
			files: []string{"acceptance/bundle/other-spelling/script"},
			want:  true,
		},
		{
			name:  "invariant config",
			files: []string{"acceptance/bundle/invariant/configs/job.yml.tmpl"},
			want:  true,
		},
		{
			name:  "test.toml enables the cloud run, out.test.toml is stale",
			files: []string{"acceptance/bundle/stale/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml above the test enables the cloud run, out.test.toml is stale",
			files: []string{"acceptance/bundle/enabled/stale/output.txt"},
			want:  true,
		},
		{
			name:  "test.toml that does not parse",
			files: []string{"acceptance/bundle/unparsable/output.txt"},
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
			name:  "out.test.toml with CRLF line endings",
			files: []string{"acceptance/bundle/local-crlf/script"},
		},
		{
			name:  "file of a deleted test",
			files: []string{"acceptance/bundle/deleted/script", "acceptance/bundle/deleted/out.test.toml"},
		},
		{
			name:  "files shared by tests",
			files: []string{"acceptance/bundle/script.prepare", "acceptance/bundle/test.toml", "acceptance/bin/helper.py", "acceptance/acceptance_test.go"},
		},
		{
			name:  "files outside acceptance",
			files: []string{"bundle/config/root.go", "libs/acceptance/script"},
		},
		{
			name: "no files",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SelectsCloudTests(".", tt.files))
		})
	}
}
