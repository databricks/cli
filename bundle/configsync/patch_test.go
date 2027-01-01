package configsync

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestApplyChangesToYAML_PreserveFormatting(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())

	tmpDir := t.TempDir()

	yamlContent := `# Comment at top
resources:
  jobs:
    "test.job":
      name: "Test Job"

      # Comment before timeout
      timeout_seconds: 3600

      tasks:
        - task_key: main
`

	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	changes := Changes{
		"resources.jobs.test.job": ResourceChanges{
			"timeout_seconds": &ConfigChangeDesc{
				Operation: OperationReplace,
				Value:     7200,
			},
		},
	}

	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	fieldChanges, skippedResources, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)
	require.Empty(t, skippedResources)
	require.Empty(t, skipped)

	fileChanges, err := ApplyChangesToYAML(ctx, b, fieldChanges)
	require.NoError(t, err)
	require.Len(t, fileChanges, 1)

	modified := fileChanges[0].ModifiedContent

	assert.Contains(t, modified, "# Comment at top")
	assert.Contains(t, modified, `"test.job":`)
	assert.Contains(t, modified, "# Comment before timeout")
	assert.Contains(t, modified, "timeout_seconds: 7200")
	assert.Equal(t, 2, strings.Count(modified, "\n\n"), "both blank lines should be preserved")
	assert.NotContains(t, modified, blankLineMarker)
}

func TestApplyChangesToYAML_SelectedJSONFile(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte("bundle:\n  name: other\n"), 0o644))
	original := `{
  "bundle": {"name": "selected"},
  "resources": {"jobs": {"job": {"name": "job \ud83d\ude00", "timeout_seconds": 3600, "max_concurrent_runs": 9007199254740993, "email_notifications": {"no_alert_for_skipped_runs": true}}}}
}
`
	jsonPath := filepath.Join(tmpDir, "custom.json")
	require.NoError(t, os.WriteFile(jsonPath, []byte(original), 0o644))

	b, err := bundle.Load(ctx, jsonPath)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	require.False(t, logdiag.HasError(ctx))

	changes := Changes{
		"resources.jobs.job": ResourceChanges{
			"timeout_seconds":     &ConfigChangeDesc{Operation: OperationReplace, Value: 7200},
			"email_notifications": &ConfigChangeDesc{Operation: OperationRemove},
			"tags":                &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{"team": "a"}},
		},
	}
	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	fieldChanges, skippedResources, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)
	require.Empty(t, skippedResources)
	require.Empty(t, skipped)

	fileChanges, err := ApplyChangesToYAML(ctx, b, fieldChanges)
	require.NoError(t, err)
	require.Len(t, fileChanges, 1)
	assert.Equal(t, jsonPath, fileChanges[0].Path)
	// Untouched members keep their layout; only the changed values are written anew.
	assert.Equal(t, `{
  "bundle": {"name": "selected"},
  "resources": {"jobs": {"job": {"name": "job \ud83d\ude00", "timeout_seconds": 7200, "max_concurrent_runs": 9007199254740993, "tags": {
          "team": "a"
        }}}}
}
`, fileChanges[0].ModifiedContent)
}

// A selected link is saved at its target, so the target's extension sets the format.
func TestApplyChangesToYAML_SelectedYAMLLinkToJSONFile(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	jsonPath := filepath.Join(tmpDir, "real.json")
	require.NoError(t, os.WriteFile(jsonPath, []byte(`{"bundle": {"name": "selected"}, "resources": {"jobs": {"job": {"name": "job", "timeout_seconds": 3600}}}}`+"\n"), 0o644))
	link := filepath.Join(tmpDir, "custom.yml")
	if err := os.Symlink("real.json", link); err != nil {
		t.Skipf("cannot create a symlink: %s", err)
	}

	b, err := bundle.Load(ctx, link)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	require.False(t, logdiag.HasError(ctx))

	changes := Changes{
		"resources.jobs.job": ResourceChanges{
			"timeout_seconds": &ConfigChangeDesc{Operation: OperationReplace, Value: 7200},
		},
	}
	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	fieldChanges, _, _, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)

	fileChanges, err := ApplyChangesToYAML(ctx, b, fieldChanges)
	require.NoError(t, err)
	require.Len(t, fileChanges, 1)
	assert.Equal(t, `{"bundle": {"name": "selected"}, "resources": {"jobs": {"job": {"name": "job", "timeout_seconds": 7200}}}}`+"\n", fileChanges[0].ModifiedContent)
}

func TestEncodeJSON(t *testing.T) {
	for _, tc := range []struct {
		desc, original, updated, want, err string
	}{
		{
			desc:     "a CRLF file keeps CRLF in what is written anew",
			original: "{\r\n  \"a\": 1\r\n}\r\n",
			updated:  `{"a": 1, "b": {"c": 2}}`,
			want:     "{\r\n  \"a\": 1,\r\n  \"b\": {\r\n    \"c\": 2\r\n  }\r\n}\r\n",
		},
		{
			desc:     "a number YAML cannot read stays as written",
			original: `{"a": 1e400, "b": 1}`,
			updated:  `{"a": 1e400, "b": 2}`,
			want:     `{"a": 1e400, "b": 2}`,
		},
		{
			desc:     "a key twice in one object is not saved",
			original: `{"a": 1, "a": 2}`,
			updated:  `{"a": 3}`,
			err:      `the file has the key "a" twice in one object`,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			doc := &yaml.Node{}
			require.NoError(t, yaml.Unmarshal([]byte(tc.updated), doc))
			got, err := encodeJSON([]byte(tc.original), doc)
			if tc.err != "" {
				assert.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
}

func TestApplyChangesToYAML_SelectedJSONFileWithYAMLComments(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	jsonPath := filepath.Join(tmpDir, "custom.json")
	require.NoError(t, os.WriteFile(jsonPath, []byte(`# kept by hand
{"bundle": {"name": "selected"}, "resources": {"jobs": {"job": {"name": "job", "timeout_seconds": 3600}}}}
`), 0o644))

	b, err := bundle.Load(ctx, jsonPath)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	require.False(t, logdiag.HasError(ctx))

	changes := Changes{
		"resources.jobs.job": ResourceChanges{
			"timeout_seconds": &ConfigChangeDesc{Operation: OperationReplace, Value: 7200},
		},
	}
	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	fieldChanges, _, _, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)

	// Rewriting the file whole would drop its comment, so the apply fails and nothing is saved.
	_, err = ApplyChangesToYAML(ctx, b, fieldChanges)
	assert.ErrorContains(t, err, "the file is not JSON")
}

func TestApplyChangesToYAML_IncludedJSONFileWithoutSelectedFile(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte("bundle:\n  name: b\ninclude:\n  - job.json\n"), 0o644))
	jsonPath := filepath.Join(tmpDir, "job.json")
	require.NoError(t, os.WriteFile(jsonPath, []byte(`{"resources": {"jobs": {"job": {"name": "job", "timeout_seconds": 3600}}}}`+"\n"), 0o644))

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	require.False(t, logdiag.HasError(ctx))

	changes := Changes{
		"resources.jobs.job": ResourceChanges{
			"timeout_seconds": &ConfigChangeDesc{Operation: OperationReplace, Value: 7200},
		},
	}
	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	fieldChanges, _, _, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)

	fileChanges, err := ApplyChangesToYAML(ctx, b, fieldChanges)
	require.NoError(t, err)
	require.Len(t, fileChanges, 1)
	assert.Equal(t, jsonPath, fileChanges[0].Path)
	// Without DATABRICKS_BUNDLE_ROOT selecting a file, the output is YAML, as it always was.
	assert.Equal(t, `"resources":
  "jobs":
    "job":
      "name": "job"
      "timeout_seconds": 7200
`, fileChanges[0].ModifiedContent)
}

// for readability of test cases
func nl(s string) string {
	return strings.TrimPrefix(s, "\n")
}

func TestPreserveBlankLines(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name: "basic",
			input: nl(`
key1: value1

key2: value2
`),
			expected: nl(`
key1: value1
# __YAMLPATCH_BLANK_LINE__
key2: value2
`),
		},
		{
			name: "no blanks",
			input: nl(`
key1: value1
key2: value2
`),
			expected: nl(`
key1: value1
key2: value2
`),
		},
		{
			name: "consecutive blanks",
			input: nl(`
key1: value1


key2: value2
`),
			expected: nl(`
key1: value1
# __YAMLPATCH_BLANK_LINE__
# __YAMLPATCH_BLANK_LINE__
key2: value2
`),
		},
		{
			name: "block scalar mid-content blank preserved",
			input: nl(`
key: |
  line1

  line2
other: value
`),
			expected: nl(`
key: |
  line1

  line2
other: value
`),
		},
		{
			name: "block scalar trailing blank becomes marker",
			input: nl(`
key: |
  line1
  line2

next: value
`),
			expected: nl(`
key: |
  line1
  line2
# __YAMLPATCH_BLANK_LINE__
next: value
`),
		},
		{
			name: "folded block scalar trailing blank",
			input: nl(`
key: >-
  line1
  line2

next: value
`),
			expected: nl(`
key: >-
  line1
  line2
# __YAMLPATCH_BLANK_LINE__
next: value
`),
		},
		{
			name: "block scalar as list item",
			input: nl(`
items:
  - |
    line1

    line2

next: value
`),
			expected: nl(`
items:
  - |
    line1

    line2
# __YAMLPATCH_BLANK_LINE__
next: value
`),
		},
		{
			name: "block scalar at EOF",
			input: nl(`
key: |
  content

`),
			expected: nl(`
key: |
  content
# __YAMLPATCH_BLANK_LINE__
`),
		},
		{
			name: "consecutive blanks inside block scalar",
			input: nl(`
key: |
  line1


  line2
next: value
`),
			expected: nl(`
key: |
  line1


  line2
next: value
`),
		},
		{
			name: "back-to-back block scalars",
			input: nl(`
key1: |
  content1

key2: |
  content2
`),
			expected: nl(`
key1: |
  content1
# __YAMLPATCH_BLANK_LINE__
key2: |
  content2
`),
		},
		{
			name: "block scalar with indent indicator",
			input: nl(`
key: |2
  line1

  line2
next: value
`),
			expected: nl(`
key: |2
  line1

  line2
next: value
`),
		},
		{
			name:     "tab lines ending a block scalar",
			input:    "key: |\n  line1\n      \n  \t\n\n  \nnext: value\n",
			expected: "key: |\n  line1\n      \n  \t\n# __YAMLPATCH_BLANK_LINE__\n# __YAMLPATCH_BLANK_LINE__\nnext: value\n",
		},
		{
			name:     "space-only lines indented past a block scalar's content",
			input:    "key: >-\n  line1\n      \n\n  line2\n    \n  \nnext: value\n",
			expected: "key: >-\n  line1\n      \n\n  line2\n    \n# __YAMLPATCH_BLANK_LINE__\nnext: value\n",
		},
		{
			name:     "block scalar indicators inside comments",
			input:    "a: # usage: |\n  x: 1\n\n  y: 2\n    \n\"b\": # usage: |\n  x: 1\n    \nc:\t# usage: >\n  x: 1\n    \nnext: value\n",
			expected: "a: # usage: |\n  x: 1\n# __YAMLPATCH_BLANK_LINE__\n  y: 2\n# __YAMLPATCH_BLANK_LINE__\n\"b\": # usage: |\n  x: 1\n# __YAMLPATCH_BLANK_LINE__\nc:\t# usage: >\n  x: 1\n# __YAMLPATCH_BLANK_LINE__\nnext: value\n",
		},
		{
			name:     "quoted keys with a # before a block scalar indicator",
			input:    "\"a #b\": |\n  one\n    \n'c '' #d': |\n  one\n    \nnext: value\n",
			expected: "\"a #b\": |\n  one\n    \n'c '' #d': |\n  one\n    \nnext: value\n",
		},
		{
			name:     "space-only line before the first content line",
			input:    "a: |\n  \n  line1\nb: |2\n      \n  line1\n",
			expected: "a: |\n\n  line1\nb: |2\n      \n  line1\n",
		},
		{
			name:     "blank lines inside quoted and plain scalars",
			input:    "a: \"one\n\n  two\"\n\nb: 'one\n  \n  two'\n\nc: one\n\n  two\n\nd: \"x\\n\\\n\n  y\"\n",
			expected: "a: \"one\n\n  two\"\n# __YAMLPATCH_BLANK_LINE__\nb: 'one\n\n  two'\n# __YAMLPATCH_BLANK_LINE__\nc: one\n\n  two\n# __YAMLPATCH_BLANK_LINE__\nd: \"x\\n\\\n\n  y\"\n",
		},
		{
			name:     "quoted scalar in a file go-yaml parses only after the block scalars are normalized",
			input:    "a: |\n    \n  line1\nb: \"one\n\n  two\"\n",
			expected: "a: |\n\n  line1\nb: \"one\n\n  two\"\n",
		},
		{
			name:     "line breaks only go-yaml counts",
			input:    "a: \"x\u2028y\rz\"\nb: \"one\n\n  two\"\nc: |\n  one\n\n  two\n\nd: e\n",
			expected: "a: \"x\u2028y\rz\"\nb: \"one\n\n  two\"\nc: |\n  one\n\n  two\n# __YAMLPATCH_BLANK_LINE__\nd: e\n",
		},
		{
			name:     "plain scalars with blank lines between lone line breaks",
			input:    "a: first\r\r  last\nb: one\u0085\u0085  two\nc: x\u2028\n\n  y\nd: |\n  one\n\n  two\n\n  three\ne: f\n",
			expected: "a: first\r\r  last\nb: one\u0085\u0085  two\nc: x\u2028\n\n  y\nd: |\n  one\n\n  two\n\n  three\ne: f\n",
		},
		{
			name:     "lone line breaks between entries",
			input:    "a: 1\rb: 2\u0085c: \"one\n\n  two\"\nd: |\n  one\n\n  two\n\ne: f\n",
			expected: "a: 1\rb: 2\u0085c: \"one\n\n  two\"\nd: |\n  one\n\n  two\n# __YAMLPATCH_BLANK_LINE__\ne: f\n",
		},
		{
			name:     "properties and comments before lone line breaks",
			input:    "a: &x # c\r  \"one\n\n  two\"\nb: !!str # c\u0085  one\n\n  two\nc: &y\u2028  'one\n\n  two'\nd: |\n  one\n\n  two\n\ne: f\n",
			expected: "a: &x # c\r  \"one\n\n  two\"\nb: !!str # c\u0085  one\n\n  two\nc: &y\u2028  'one\n\n  two'\nd: |\n  one\n\n  two\n# __YAMLPATCH_BLANK_LINE__\ne: f\n",
		},
		{
			name:     "quoted scalar right after a key on the first line after a byte order mark",
			input:    "\xef\xbb\xbf{\"a\":\"one\n\n  two\"}\n",
			expected: "\xef\xbb\xbf{\"a\":\"one\n\n  two\"}\n",
		},
		{
			name:     "blank lines after a line separator and after properties",
			input:    "a: x\u2028\n\nb: \"one\n\n  two\"\nc: &d # e\n\n  'first\n\n  last'\n",
			expected: "a: x\u2028\n# __YAMLPATCH_BLANK_LINE__\nb: \"one\n\n  two\"\nc: &d # e\n# __YAMLPATCH_BLANK_LINE__\n  'first\n\n  last'\n",
		},
		{
			name:     "plain scalar with CRLF line endings before a block scalar",
			input:    "a: first\r\n\r\n  last\r\nb: |\n  one\n\n  two\n\n  three\nc: d\n",
			expected: "a: first\r\n\r\n  last\r\nb: |\n  one\n\n  two\n\n  three\nc: d\n",
		},
		{
			name:     "tab line before the first content line",
			input:    "key: |\n  \t\n  line1\nnext: value\n",
			expected: "key: |\n\n  line1\nnext: value\n",
		},
		{
			name:     "folded block scalar empties tab lines",
			input:    "key: >+\n  line1\n  \t\n  line2\n\nnext: value\n",
			expected: "key: >+\n  line1\n\n  line2\n\nnext: value\n",
		},
		{
			name: "keep chomping keeps trailing blanks",
			input: nl(`
key: |+
  line1

next: value
`),
			expected: nl(`
key: |+
  line1

next: value
`),
		},
		{
			name: "block scalar under a list item key",
			input: nl(`
- key: |+
    line1
  other: value

- next: value
`),
			expected: nl(`
- key: |+
    line1
  other: value
# __YAMLPATCH_BLANK_LINE__
- next: value
`),
		},
		{
			name:     "keep chomping under a list item key",
			input:    "- key: >+\n    line1\n\n  other: value\n- empty: |+\n\n  other: value\n",
			expected: "- key: >+\n    line1\n\n  other: value\n- empty: |+\n\n  other: value\n",
		},
		{
			name: "trailing blank line",
			input: `key: value

`,
			expected: `key: value
# __YAMLPATCH_BLANK_LINE__
`,
		},
		{
			name: "indented content",
			input: nl(`
resources:
  jobs:
    my_job:
      name: test

      tasks:
        - task_key: main

      tags:
        env: dev
`),
			expected: nl(`
resources:
  jobs:
    my_job:
      name: test
# __YAMLPATCH_BLANK_LINE__
      tasks:
        - task_key: main
# __YAMLPATCH_BLANK_LINE__
      tags:
        env: dev
`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, string(preserveBlankLines([]byte(tt.input))))
		})
	}
}

func TestRestoreBlankLines(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name: "basic",
			input: nl(`
key1: value1
# __YAMLPATCH_BLANK_LINE__
key2: value2
`),
			expected: nl(`
key1: value1

key2: value2
`),
		},
		{
			name: "indented marker",
			input: nl(`
  key1: value1
  # __YAMLPATCH_BLANK_LINE__
  key2: value2
`),
			expected: nl(`
  key1: value1

  key2: value2
`),
		},
		{
			name: "encoder-added blank next to marker is deduplicated",
			input: nl(`
key1: value1
# __YAMLPATCH_BLANK_LINE__

key2: value2
`),
			expected: nl(`
key1: value1

key2: value2
`),
		},
		{
			name: "encoder-added standalone blank is kept",
			input: nl(`
key1: value1

key2: value2
`),
			expected: nl(`
key1: value1

key2: value2
`),
		},
		{
			name: "encoder-added blank near block scalar",
			input: nl(`
key: |
  line1

  line2

# __YAMLPATCH_BLANK_LINE__
next: value
`),
			expected: nl(`
key: |
  line1

  line2

next: value
`),
		},
		{
			name:     "whitespace-only block scalar lines are kept",
			input:    "key: |-\n  line1\n      \n  \t\n\n  line2\n# __YAMLPATCH_BLANK_LINE__\nnext: value\n",
			expected: "key: |-\n  line1\n      \n  \t\n\n  line2\n\nnext: value\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, string(restoreBlankLines([]byte(tt.input))))
		})
	}
}

func TestPreserveAndRestoreRoundTrip(t *testing.T) {
	// Tabs are not valid for YAML indentation but can appear in block scalar values.
	input := nl(`
resources:
  jobs:
    my_job:
      name: "test	job"

      description: |
        Multi-line description.

        Second paragraph.

      tasks:
        - task_key: main
          description: >-
            Folded text
            on two lines.

          notebook_task:
            notebook_path: /notebook

      tags:
        env: dev
        team: data-eng
`)
	assert.Equal(t, input, string(restoreBlankLines(preserveBlankLines([]byte(input)))))
}

func TestKeepMarkersSearchesTheTailOfARejectedGroup(t *testing.T) {
	// A scalar with 1000 blank lines inside it and one after it, then another blank line.
	scalar := make([]int, 1001)
	for i := range scalar {
		scalar[i] = i
	}
	calls := 0
	kept := keepMarkers(nil, [][]int{scalar, {2000}}, func(at []int) bool {
		calls++
		return !slices.ContainsFunc(at, func(i int) bool { return i < 1000 })
	})
	assert.Equal(t, []int{1000, 2000}, kept)
	assert.Less(t, calls, 30)
}

func TestKeepMarkersKeepsTheHeadOfARejectedGroup(t *testing.T) {
	calls := 0
	kept := keepMarkers(nil, [][]int{{0, 1, 2, 3}}, func(at []int) bool {
		calls++
		return !slices.ContainsFunc(at, func(i int) bool { return i == 1 || i == 2 })
	})
	assert.Equal(t, []int{3, 0}, kept)
	assert.Less(t, calls, 8)
}

func TestApplyChangeScalarParents(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		path    string
		want    string
	}{
		{"string", "parent: text\n", "parent.key", ""},
		{"quoted null", "parent: \"null\"\n", "parent.key", ""},
		{"empty string", "parent: \"\"\n", "parent.key", ""},
		{"boolean", "parent: false\n", "parent.key", ""},
		{"anchored null", "parent: &shared null\nother: *shared\n", "parent.key", ""},
		{"aliased null", "other: &shared null\nparent: *shared\n", "parent.key", ""},
		{"anchored container", "parent: &shared {tags: null}\nother: *shared\n", "parent.tags.key", ""},
		{"nonzero index", "parent: null\n", "parent[1].key", ""},
		{"append", "parent: null\n", "parent[*]", "parent: [value]"},
		{"nested sequence", "parent: ~\n", "parent[0].key", "parent: [{key: value}]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := applyChangeToContent(t.Context(), []byte(tc.content), FieldChange{
				WritePath: tc.path,
				Change:    &ConfigChangeDesc{Operation: OperationAdd, Value: "value"},
			})
			if tc.want == "" {
				assert.ErrorContains(t, err, "scalar can not be a container")
				return
			}
			require.NoError(t, err)
			assert.YAMLEq(t, tc.want, string(result))
		})
	}
}

func TestApplyChangeAddToExistingKey(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		path    string
		want    string
	}{
		{"scalar", "tasks:\n  - task_key: main\n    job_cluster_key: old\n", "tasks[0].job_cluster_key", "tasks: [{task_key: main, job_cluster_key: value}]"},
		{"null", "parameters:\n  - name: p\n    value:\n", "parameters[0].value", "parameters: [{name: p, value: value}]"},
		{"sequence index inserts", "parent:\n  - a\n", "parent[0]", "parent: [value, a]"},
		{"merge key adds", "defaults: &d\n  job_cluster_key: old\ntasks:\n  - <<: *d\n    task_key: main\n", "tasks[0].job_cluster_key", "defaults: {job_cluster_key: old}\ntasks: [{task_key: main, job_cluster_key: value}]"},
		{"through an alias", "defaults: &d\n  k: old\njob: *d\n", "job.k", "defaults: {k: value}\njob: {k: value}"},
		{"under an anchor", "parameters:\n  - &p\n    name: p\n    value: old\n  - <<: *p\n    name: q\n", "parameters[0].value", "parameters: [{name: p, value: value}, {name: q, value: value}]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := applyChangeToContent(t.Context(), []byte(tc.content), FieldChange{
				WritePath: tc.path,
				Change:    &ConfigChangeDesc{Operation: OperationAdd, Value: "value"},
			})
			require.NoError(t, err)
			assert.YAMLEq(t, tc.want, string(result))
		})
	}
}

func TestApplyChangeKeepsAnchoredKey(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"anchored null", "parameters:\n  - name: p\n    value: &v\n  - name: q\n    value: *v\n"},
		{"anchored scalar", "parameters:\n  - name: p\n    value: &v old\n  - name: q\n    value: *v\n"},
		{"anchor inside the value", "parameters:\n  - name: p\n    value: {k: &v old}\n  - name: q\n    value: *v\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := applyChangeToContent(t.Context(), []byte(tc.content), FieldChange{
				WritePath: "parameters[0].value",
				Change:    &ConfigChangeDesc{Operation: OperationAdd, Value: "value"},
			})
			assert.ErrorContains(t, err, "already exists")
		})
	}
}

func TestApplyChangeNullParentComments(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		path    string
		want    string
	}{
		{"root", "# head\nnull # inline\n# foot\n", "key", "key: value"},
		{"sequence item", "parent:\n  # head\n  - null # inline\n  # foot\n", "parent[0].key", "parent: [{key: value}]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := applyChangeToContent(t.Context(), []byte(tc.content), FieldChange{
				WritePath: tc.path,
				Change:    &ConfigChangeDesc{Operation: OperationAdd, Value: "value"},
			})
			require.NoError(t, err)
			assert.YAMLEq(t, tc.want, string(result))
			for _, comment := range []string{"# head", "# inline", "# foot"} {
				assert.Equal(t, 1, strings.Count(string(result), comment), "%s in %s", comment, result)
			}
		})
	}
}

// applyChangeToContent applies one change to content and encodes the result.
func applyChangeToContent(ctx context.Context, content []byte, fieldChange FieldChange) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil, err
	}
	if err := applyChange(ctx, &doc, fieldChange); err != nil {
		return nil, err
	}
	return encodeYAML(&doc)
}

// syncChanges runs ApplyChangesToYAML on a file for the given changes.
func syncChanges(t *testing.T, content string, fieldChanges ...FieldChange) (string, error) {
	file := filepath.Join(t.TempDir(), "databricks.yml")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o644))
	for i := range fieldChanges {
		fieldChanges[i].FilePath = file
	}
	changes, err := ApplyChangesToYAML(t.Context(), nil, fieldChanges)
	if err != nil {
		return "", err
	}
	require.Len(t, changes, 1)
	return changes[0].ModifiedContent, nil
}

// syncField runs ApplyChangesToYAML on a file for one added field.
func syncField(t *testing.T, content, path, value string) string {
	out, err := syncChanges(t, content, FieldChange{
		WritePath: path,
		Change:    &ConfigChangeDesc{Operation: OperationAdd, Value: value},
	})
	require.NoError(t, err)
	return out
}

func TestApplyChangeKeepsWhitespaceOnlyLines(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		value   string
		want    string
	}{
		// The encoder can write these values as block scalars.
		{"spaces under null parent", "tags: null\n", "one\n    \nthree", `tags: {key: "one\n    \nthree"}`},
		{"tab under null parent", "tags: null\n", "one\n\t\nthree", `tags: {key: "one\n\t\nthree"}`},
		{"tab under existing parent", "tags:\n  other: x\n", "one\n\t\nthree", `tags: {other: x, key: "one\n\t\nthree"}`},
		// Untouched block scalars keep their whitespace-only lines and their style.
		{"untouched block scalar", "script: |-\n  one\n      \n  \t\n  three\ntags: null\n", "value", `{script: "one\n    \n\t\nthree", tags: {key: value}}`},
		{"untouched keep block scalar", "script: |+\n  one\n\ntags: null\n", "value", `{script: "one\n\n", tags: {key: value}}`},
		{"untouched block scalar at end of file", "tags: null\nscript: |\n  one\n  \t\n", "value", `{script: "one\n\t\n", tags: {key: value}}`},
		{"untouched keep block scalars under list item keys", "items:\n  - script: >+\n      one\n\n    other: x\n  - script: |+\n\n    other: x\ntags: null\n", "value", `{items: [{script: "one\n\n", other: x}, {script: "\n", other: x}], tags: {key: value}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := syncField(t, tc.content, "tags.key", tc.value)
			assert.YAMLEq(t, tc.want, out)
			if strings.Contains(tc.content, "script: |") {
				assert.Contains(t, out, "script: |")
			}
		})
	}
}

func TestApplyChangeKeepsSpaceOnlyLinesOfUntouchedBlockScalars(t *testing.T) {
	for _, script := range []string{
		"script: |\n  one\n      \n\n  three\n",
		"script: >-\n  one\n      \n  three\n    \n",
		"script: |2\n      \n  one\n",
		"items:\n  - script: |+\n      one\n        \n\n    other: x\n",
		"items:\n  - |2\n      one\n        \n  - script: >2-\n        one\n          \n",
		"\"a #b\": |\n  one\n    \n'c '' #d': |\n  one\n    \n",
		"script: &s !!str |\n  one\n    \n\n  two\nother: *s\n",
		"items:\n  - &t >-\n    one\n      \n\n    two\n",
	} {
		out := syncField(t, script+"tags: null\n", "tags.key", "value")
		assert.Equal(t, script+"tags:\n  key: value\n", out)
		assert.Equal(t, out, syncField(t, out, "tags.key", "value"))
	}
}

func TestApplyChangeKeepsUntouchedMultilineFlowScalars(t *testing.T) {
	rename := FieldChange{
		WritePath: "job.name",
		Change:    &ConfigChangeDesc{Operation: OperationReplace, Value: "new"},
	}
	for _, tc := range []struct {
		name   string
		scalar string
		want   string
	}{
		{
			name:   "double-quoted",
			scalar: "\"first\n\n    last\"",
			want:   `"first\nlast"`,
		},
		{
			name:   "single-quoted",
			scalar: "'first\n\n    last'",
			want:   "'first\n\n    last'",
		},
		{
			name:   "plain",
			scalar: "first\n\n    last",
			want:   "|-\n    first\n    last",
		},
		{
			name:   "escapes and whitespace-only lines",
			scalar: "\"a\\n\\\n    \n\n    b # c\"",
			want:   `"a\n\n\nb # c"`,
		},
		{
			name:   "escaped quotes",
			scalar: "\"say \\\"hi\\\"\n\n    there\"",
			want:   `"say \"hi\"\nthere"`,
		},
		{
			name:   "quote escapes and a block indicator",
			scalar: "&d !!str 'it''s\n\n    x: | # y\n    z'",
			want:   "&d !!str 'it''s\n\n    x: | # y z'",
		},
		{
			name:   "in a flow sequence",
			scalar: "[p\n\n    q, \"r\n\n    s\"]",
			want:   `["p\nq", "r\ns"]`,
		},
		{
			name:   "after properties and a comment with quotes",
			scalar: "&d # it's \"shared\"\n\n    'first\n\n    last'",
			want:   "&d 'first\n\n    last' # it's \"shared\"",
		},
		{
			name:   "plain after properties on an earlier line",
			scalar: "!!str\n\n    first\n\n    last",
			want:   "!!str |-\n    first\n    last",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := "job:\n  name: old\n  description: " + tc.scalar + "\n\n  timeout_seconds: 10\n"
			out, err := syncChanges(t, content, rename)
			require.NoError(t, err)
			assert.Equal(t, "job:\n  name: new\n  description: "+tc.want+"\n\n  timeout_seconds: 10\n", out)

			var before, after map[string]map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(content), &before))
			require.NoError(t, yaml.Unmarshal([]byte(out), &after))
			assert.Equal(t, before["job"]["description"], after["job"]["description"])

			again, err := syncChanges(t, out, rename)
			require.NoError(t, err)
			assert.Equal(t, out, again)
		})
	}
}

func TestApplyChangeKeepsMultilineFlowScalarsAfterOtherLineBreaks(t *testing.T) {
	// A lone CR and LS are line breaks to go-yaml too.
	content := "job:\n  name: old\n  note: \"x\u2028y\rz\"\n  description: \"first\n\n    last\"\n"
	out, err := syncChanges(t, content, FieldChange{
		WritePath: "job.name",
		Change:    &ConfigChangeDesc{Operation: OperationReplace, Value: "new"},
	})
	require.NoError(t, err)

	var doc map[string]map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &doc))
	assert.Equal(t, "first\nlast", doc["job"]["description"])
}

func TestApplyChangeKeepsBlankLinesAfterIndicatorsInComments(t *testing.T) {
	for _, header := range []string{"job: # usage: |", "\"job\": # usage: |", "job:\t# usage: |"} {
		out := syncField(t, header+"\n  name: x\n    \nnext: y\ntags: null\n", "tags.key", "value")
		assert.Contains(t, out, "  name: x\n\nnext: y\n")
	}
}

func TestApplyChangeQuotesWhitespaceOnlyLinesUnderNullParent(t *testing.T) {
	assert.Equal(t, "tags:\n  key: |-\n    one\n    two\n", syncField(t, "tags: null\n", "tags.key", "one\ntwo"))

	out := syncField(t, "tags: null\n", "tags.key", "one\n    \nthree")
	assert.Equal(t, "tags:\n  key: \"one\\n    \\nthree\"\n", out)

	// A later sync that rewrites the file keeps the value.
	out = syncField(t, out, "tags.other", "x")
	assert.YAMLEq(t, `tags: {key: "one\n    \nthree", other: x}`, out)
}

func TestApplyChangeReusesExistingParent(t *testing.T) {
	for _, parent := range []string{"null", "~", "", "{}"} {
		t.Run(parent, func(t *testing.T) {
			content := "resources: " + parent + " # base resources\ntargets:\n  dev:\n    resources:\n      jobs:\n        job:\n          tags:\n            existing: preserved # existing tag\n"
			result, err := applyChangeToContent(t.Context(), []byte(content), FieldChange{
				WritePath:    "resources.jobs.job.tags.added",
				AltWritePath: "targets.dev.resources.jobs.job.tags.added",
				Change:       &ConfigChangeDesc{Operation: OperationAdd, Value: "value"},
			})
			require.NoError(t, err)
			assert.YAMLEq(t, content+"            added: value\n", string(result))
			assert.Contains(t, string(result), "# base resources")
			assert.Contains(t, string(result), "existing: preserved # existing tag")
		})
	}
}

func TestApplyChangeMaterializesPrimaryNullParent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		parent string
	}{
		{"missing alternative parent", "{}"},
		{"null alternative parent", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := "targets:\n  dev:\n    resources: " + tc.parent + "\n"
			result, err := applyChangeToContent(t.Context(), []byte("resources: null\n"+target), FieldChange{
				WritePath:    "resources.jobs.job.tags.added",
				AltWritePath: "targets.dev.resources.jobs.job.tags.added",
				Change:       &ConfigChangeDesc{Operation: OperationAdd, Value: "value"},
			})
			require.NoError(t, err)
			assert.YAMLEq(t, `resources:
  jobs:
    job:
      tags:
        added: value
`+target, string(result))
		})
	}
}

func TestApplyChangeKeepsAnchors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		content   string
		operation OperationType
		path      string
		want      string
	}{
		{
			name:      "replace anchored node",
			content:   "a: &x\n  k: 1\nb: *x\nc: *x\n",
			operation: OperationReplace,
			path:      "a",
			want:      "a: 2\nb: &x\n  k: 1\nc: *x\n",
		},
		{
			name:      "replace commented anchored node",
			content:   "a: &x 1 # c\nb: *x\n",
			operation: OperationReplace,
			path:      "a",
			want:      "a: 2 # c\nb: &x 1\n",
		},
		{
			name:      "remove ancestor of anchored node",
			content:   "tasks:\n  - task_key: a\n    libraries: &libs\n      - whl: a.whl\n  - task_key: b\n    libraries: *libs\n",
			operation: OperationRemove,
			path:      "tasks[0]",
			want:      "tasks:\n  - task_key: b\n    libraries: &libs\n      - whl: a.whl\n",
		},
		{
			name:      "nested anchor",
			content:   "a: &outer\n  x: &inner 1\nb: *inner\nc: *outer\nd: *inner\n",
			operation: OperationRemove,
			path:      "a",
			want:      "b: &inner 1\nc: &outer\n  x: 1\nd: *inner\n",
		},
		{
			name:      "reused anchor name",
			content:   "a: &outer\n  x: &inner 1\nb: &inner 2\nc: *outer\nd: *inner\n",
			operation: OperationRemove,
			path:      "a",
			want:      "b: &inner 2\nc: &outer\n  x: 1\nd: *inner\n",
		},
		{
			name:      "remove node with inner alias",
			content:   "a:\n  x: &x 1\n  y: *x\nb: *x\n",
			operation: OperationRemove,
			path:      "a",
			want:      "b: &x 1\n",
		},
		{
			name:      "replace node with inner alias",
			content:   "a:\n  x: &x\n    - 1\n  y: *x # same\nb: *x\nc: *x\n",
			operation: OperationReplace,
			path:      "a",
			want:      "a: 2\nb: &x\n  - 1\nc: *x\n",
		},
		{
			name:      "anchored key",
			content:   "a: 1\n&k b: 2\nc: *k\n",
			operation: OperationRemove,
			path:      "b",
			want:      "a: 1\nc: &k b\n",
		},
		{
			name:      "edit through alias",
			content:   "a: &x\n  k: 1\nb: *x\n",
			operation: OperationReplace,
			path:      "b.k",
			want:      "a: &x\n  k: 2\nb: *x\n",
		},
		{
			name:      "remove nested anchor through alias",
			content:   "a: &x\n  k: &y 1\n  n: 3\nb: *x\nc: *y\n",
			operation: OperationRemove,
			path:      "b.k",
			want:      "a: &x\n  n: 3\nb: *x\nc: &y 1\n",
		},
		{
			name:      "commented alias",
			content:   "a: &x\n  - 1\nb: *x # shared\nc: *x\n",
			operation: OperationRemove,
			path:      "a",
			want:      "# shared\nb: &x\n  - 1\nc: *x\n",
		},
		{
			name:      "replace alias",
			content:   "a: &x 1\nb: *x\n",
			operation: OperationReplace,
			path:      "b",
			want:      "a: &x 1\nb: 2\n",
		},
		{
			name:      "alias to kept anchor",
			content:   "c: &c 1\na: &x\n  k: *c\nb: *x\n",
			operation: OperationRemove,
			path:      "a",
			want:      "c: &c 1\nb: &x\n  k: *c\n",
		},
		{
			name:      "alias to reused anchor name",
			content:   "c: &c 1\na: &x\n  k: *c\nd: &c 2\nb: *x\n",
			operation: OperationRemove,
			path:      "a",
			want:      "c: &c 1\nd: &c 2\nb: &x\n  k: 1\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := applyChangeToContent(t.Context(), []byte(tc.content), FieldChange{
				WritePath: tc.path,
				Change:    &ConfigChangeDesc{Operation: tc.operation, Value: 2},
			})
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(result))
		})
	}
}

func TestSourceDocsWritten(t *testing.T) {
	file := filepath.Join(t.TempDir(), "databricks.yml")
	require.NoError(t, os.WriteFile(file, []byte(`base: &base
  a: 1
  nested:
    x: 1
alias: *base
merged:
  <<: *base
  b: 2
anchored: &anchored
  <<: *base
targets:
  dev:
    merged:
      <<: *base
`), 0o644))

	for _, tc := range []struct {
		name, path, altPath string
		shadowed            bool
		key                 bool
		addPath             string
	}{
		{"written", "merged.b", "", false, true, "merged.b"},
		{"inherited", "merged.a", "", false, false, "merged.a"},
		{"inherited parent", "merged.nested.x", "", false, false, ""},
		{"through alias", "alias.a", "", false, true, ""},
		{"under anchor", "anchored.a", "", false, false, ""},
		{"written in anchor", "base.a", "", false, true, ""},
		{"missing parent", "missing.a", "", false, false, ""},
		{"alternative only", "missing.a", "targets.dev.merged.a", false, false, "targets.dev.merged.a"},
		{"both scopes", "merged.a", "targets.dev.merged.a", false, false, "merged.a"},
		{"both scopes, shadowed", "merged.a", "targets.dev.merged.a", true, false, "targets.dev.merged.a"},
		{"shadowed", "merged.a", "", true, false, ""},
		{"written, shadowed", "merged.b", "targets.dev.merged.b", true, false, "targets.dev.merged.b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, addPath := sourceDocs{}.written(file, tc.path, tc.altPath, tc.shadowed)
			assert.Equal(t, tc.key, key)
			assert.Equal(t, tc.addPath, addPath)
		})
	}

	key, addPath := sourceDocs{}.written(filepath.Join(t.TempDir(), "missing.yml"), "a.b", "", false)
	assert.True(t, key)
	assert.Empty(t, addPath)
}

func TestSourceDocsAddSkipReason(t *testing.T) {
	file := filepath.Join(t.TempDir(), "databricks.yml")
	require.NoError(t, os.WriteFile(file, []byte(`base: &base
  a: 1
  nested:
    x: 1
alias: *base
merged:
  <<: *base
  b: 2
anchored: &anchored
  <<: *base
chained:
  <<: [*anchored]
lonely: &lonely
  d: 1
empty:
pinned:
  c: &pin null
scalar: ${var.value}
targets:
  dev:
    merged:
      b: 2
`), 0o644))

	scalarReason := "the file sets a parent of it to a scalar"
	for _, tc := range []struct {
		name, path, altPath string
		want                string
	}{
		{"own mapping", "merged.c", "", ""},
		{"inherited parent", "merged.nested.y", "", sharedAddReason},
		{"new parent", "merged.other.y", "", ""},
		{"inherited through a merged anchor", "chained.nested.y", "", sharedAddReason},
		{"through alias", "alias.c", "", sharedAddReason},
		{"under aliased anchor", "anchored.c", "", sharedAddReason},
		{"under anchor nothing aliases", "lonely.e", "", ""},
		{"null parent", "empty.c", "", ""},
		{"alternative over inherited parent", "merged.nested.y", "targets.dev.merged.c", ""},
		{"anchored key over shared alternative", "pinned.c", "alias.c", sharedAddReason},
		{"anchored null parent", "pinned.c.x", "", sharedAddReason},
		{"scalar parent", "scalar.c", "", scalarReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, sourceDocs{}.addSkipReason(file, tc.path, tc.altPath))
		})
	}

	assert.Empty(t, sourceDocs{}.addSkipReason(filepath.Join(t.TempDir(), "missing.yml"), "a.b", ""))
}

// TestSourceDocsReadJSONAsLoaded fences that a .json file is read as loading reads it:
// a surrogate pair escape, which the YAML parser rejects, leaves the file readable.
func TestSourceDocsReadJSONAsLoaded(t *testing.T) {
	file := filepath.Join(t.TempDir(), "custom.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"description": "\ud83d\ude80", "merged": {"b": 2}, "scalar": "x"}`), 0o644))

	key, addPath := sourceDocs{}.written(file, "merged.a", "", false)
	assert.False(t, key)
	assert.Equal(t, "merged.a", addPath)
	key, addPath = sourceDocs{}.written(file, "merged.b", "", true)
	assert.False(t, key)
	assert.Empty(t, addPath)
	assert.Equal(t, "the file sets a parent of it to a scalar", sourceDocs{}.addSkipReason(file, "scalar.c", ""))
}
