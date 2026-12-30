package python

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynassert"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeLocations(t *testing.T) {
	pythonLocation := diag.Location{File: "foo.py", Line: 1, Column: 1}
	generatedLocation := diag.Location{File: generatedFileName, Line: 1, Column: 1}
	yamlLocation := diag.Location{File: "foo.yml", Line: 1, Column: 1}

	locations := newPythonLocations()
	putPythonLocation(locations, dyn.MustPathFromString("foo"), pythonLocation)

	input := dyn.NewValue(
		map[string]dyn.Value{
			"foo": dyn.V(
				map[string]dyn.Value{
					"baz": dyn.NewValue("baz", []diag.Location{yamlLocation}),
					"qux": dyn.NewValue("baz", []diag.Location{generatedLocation, yamlLocation}),
				},
			),
			"bar": dyn.NewValue("baz", []diag.Location{generatedLocation}),
		},
		[]diag.Location{yamlLocation},
	)

	expected := dyn.NewValue(
		map[string]dyn.Value{
			"foo": dyn.NewValue(
				map[string]dyn.Value{
					// pythonLocation is appended to the beginning of the list if absent
					"baz": dyn.NewValue("baz", []diag.Location{pythonLocation, yamlLocation}),
					// generatedLocation is replaced by pythonLocation
					"qux": dyn.NewValue("baz", []diag.Location{pythonLocation, yamlLocation}),
				},
				[]diag.Location{pythonLocation},
			),
			// if location is unknown, we keep it as-is
			"bar": dyn.NewValue("baz", []diag.Location{generatedLocation}),
		},
		[]diag.Location{yamlLocation},
	)

	actual, err := mergePythonLocations(input, locations)

	assert.NoError(t, err)
	dynassert.Equal(t, expected, actual)
}

func TestFindLocation(t *testing.T) {
	location0 := diag.Location{File: "foo.py", Line: 1, Column: 1}
	location1 := diag.Location{File: "foo.py", Line: 2, Column: 1}

	locations := newPythonLocations()
	putPythonLocation(locations, dyn.MustPathFromString("foo"), location0)
	putPythonLocation(locations, dyn.MustPathFromString("foo.bar"), location1)

	actual, exists := findPythonLocation(locations, dyn.MustPathFromString("foo.bar"))

	assert.True(t, exists)
	assert.Equal(t, location1, actual)
}

func TestFindLocation_indexPathComponent(t *testing.T) {
	location0 := diag.Location{File: "foo.py", Line: 1, Column: 1}
	location1 := diag.Location{File: "foo.py", Line: 2, Column: 1}
	location2 := diag.Location{File: "foo.py", Line: 3, Column: 1}

	locations := newPythonLocations()
	putPythonLocation(locations, dyn.MustPathFromString("foo"), location0)
	putPythonLocation(locations, dyn.MustPathFromString("foo.bar"), location1)
	putPythonLocation(locations, dyn.MustPathFromString("foo.bar[0]"), location2)

	actual, exists := findPythonLocation(locations, dyn.MustPathFromString("foo.bar[0]"))

	assert.True(t, exists)
	assert.Equal(t, location2, actual)
}

func TestFindLocation_closestAncestorLocation(t *testing.T) {
	location0 := diag.Location{File: "foo.py", Line: 1, Column: 1}
	location1 := diag.Location{File: "foo.py", Line: 2, Column: 1}

	locations := newPythonLocations()
	putPythonLocation(locations, dyn.MustPathFromString("foo"), location0)
	putPythonLocation(locations, dyn.MustPathFromString("foo.bar"), location1)

	actual, exists := findPythonLocation(locations, dyn.MustPathFromString("foo.bar.baz"))

	assert.True(t, exists)
	assert.Equal(t, location1, actual)
}

func TestFindLocation_unknownLocation(t *testing.T) {
	location0 := diag.Location{File: "foo.py", Line: 1, Column: 1}
	location1 := diag.Location{File: "foo.py", Line: 2, Column: 1}

	locations := newPythonLocations()
	putPythonLocation(locations, dyn.MustPathFromString("foo"), location0)
	putPythonLocation(locations, dyn.MustPathFromString("foo.bar"), location1)

	_, exists := findPythonLocation(locations, dyn.MustPathFromString("bar"))

	assert.False(t, exists)
}

func TestLoadOutput(t *testing.T) {
	location := diag.Location{File: "my_job.py", Line: 1, Column: 1}
	bundleRoot := t.TempDir()
	output := `{
		"resources": {
			"jobs": {
				"my_job": {
					"name": "my_job",
					"tasks": [
						{
							"task_key": "my_task",
							"notebook_task": {
								"notebook_path": "my_notebook"
							}
						}
					]
				}
			}
		}
	}`

	locations := newPythonLocations()
	putPythonLocation(
		locations,
		dyn.MustPathFromString("resources.jobs.my_job"),
		location,
	)

	value, diags := loadOutput(
		bundleRoot,
		bytes.NewReader([]byte(output)),
		locations,
	)

	assert.Equal(t, diag.Diagnostics{}, diags)

	name, err := dyn.Get(value, "resources.jobs.my_job.name")
	require.NoError(t, err)
	require.Equal(t, []diag.Location{location}, name.Locations())
}

func TestParsePythonLocations_absolutePath(t *testing.T) {
	// output can contain absolute path that is outside of the bundle root
	expected := diag.Location{File: "/Shared/foo.py", Line: 1, Column: 2}

	input := `{"path": "foo", "file": "/Shared/foo.py", "line": 1, "column": 2}`
	reader := bytes.NewReader([]byte(input))
	locations, err := parsePythonLocations("/tmp/", reader)

	assert.NoError(t, err)

	assert.True(t, locations.keys["foo"].exists)
	assert.Equal(t, expected, locations.keys["foo"].location)
}

func TestParsePythonLocations_relativePath(t *testing.T) {
	// output can contain relative paths, we expect all locations to be absolute
	// at this stage of mutator pipeline
	expected := diag.Location{File: filepath.Clean("/tmp/my_project/foo.py"), Line: 1, Column: 2}

	input := `{"path": "foo", "file": "foo.py", "line": 1, "column": 2}`
	reader := bytes.NewReader([]byte(input))
	locations, err := parsePythonLocations(filepath.Clean("/tmp/my_project"), reader)

	assert.NoError(t, err)

	assert.True(t, locations.keys["foo"].exists)
	assert.Equal(t, expected, locations.keys["foo"].location)
}

func TestParsePythonLocations_pathKeys(t *testing.T) {
	// path_keys say where each key begins and ends, unlike the joined path
	expected := diag.Location{File: "/Shared/foo.py", Line: 1, Column: 2}

	input := `{"path": "resources.jobs.a.b", "path_keys": ["resources", "jobs", "a.b"], "file": "/Shared/foo.py", "line": 1, "column": 2}`
	reader := bytes.NewReader([]byte(input))
	locations, err := parsePythonLocations("/tmp/", reader)

	require.NoError(t, err)

	jobs := locations.keys["resources"].keys["jobs"]
	assert.Equal(t, expected, jobs.keys["a.b"].location)
	assert.NotContains(t, jobs.keys, "a")
}

func TestParsePythonLocations_keyNotValidPathSyntax(t *testing.T) {
	// databricks-bundles versions without path_keys join keys with "." without escaping
	expected := diag.Location{File: "/Shared/foo.py", Line: 1, Column: 2}

	input := `{"path": "resources.jobs.foo[bar]", "file": "/Shared/foo.py", "line": 1, "column": 2}
{"path": "resources.jobs.reports[", "file": "/Shared/foo.py", "line": 1, "column": 2}`
	reader := bytes.NewReader([]byte(input))
	locations, err := parsePythonLocations("/tmp/", reader)

	require.NoError(t, err)

	jobs := locations.keys["resources"].keys["jobs"]
	assert.Equal(t, expected, jobs.keys["foo[bar]"].location)
	assert.Equal(t, expected, jobs.keys["reports["].location)
}

func TestParseJoinedPythonPath(t *testing.T) {
	tests := []struct {
		input    string
		expected dyn.Path
	}{
		{"resources.jobs.job_0", dyn.MustPathFromString("resources.jobs.job_0")},
		{"resources.jobs.job_0.tasks[0]", dyn.MustPathFromString("resources.jobs.job_0.tasks[0]")},
		// "a.b" can't be told apart from field b of job a
		{"resources.jobs.a.b", dyn.MustPathFromString("resources.jobs.a.b")},
		{"resources.jobs.foo[bar]", dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("foo[bar]"))},
		{"resources.jobs.reports[", dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("reports["))},
		{"resources.jobs.x[0]", dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("x[0]"))},
		{"resources.jobs.[0]", dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("[0]"))},
		{"resources.jobs.a.", dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("a."))},
		{"resources.jobs..hidden", dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key(".hidden"))},
		// an empty key stays the third component instead of the location being attached to
		// resources.jobs; dyn.Key("") equals dyn.Index(0), so lookups of key "" find it
		{"resources.jobs.", dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key(""))},
		{"resources.jobs.a.b[0]", dyn.MustPathFromString("resources.jobs.a.b[0]")},
		{"sync.include[0]", dyn.MustPathFromString("sync.include[0]")},
		{"foo[bar].baz", dyn.NewPath(dyn.Key("foo[bar]"), dyn.Key("baz"))},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			assert.Equal(t, tc.expected, parseJoinedPythonPath(tc.input))
		})
	}
}

func TestFindPythonLocation_keyWithDot(t *testing.T) {
	// databricks-bundles versions without path_keys write the key "a.b" unescaped, so it is stored as two keys
	expected := diag.Location{File: "foo.py", Line: 1, Column: 2}
	locations := newPythonLocations()
	putPythonLocation(locations, parseJoinedPythonPath("resources.jobs.a.b"), expected)

	actual, exists := findPythonLocation(locations, dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("a.b"), dyn.Key("name")))

	assert.True(t, exists)
	assert.Equal(t, expected, actual)
}

func TestParsePythonPath(t *testing.T) {
	tests := []struct {
		keys     []string
		expected dyn.Path
	}{
		{[]string{"resources", "jobs", "a.b"}, dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("a.b"))},
		{[]string{"resources", "jobs", "x[0]", "tasks[0]"}, dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("x[0]"), dyn.Key("tasks"), dyn.Index(0))},
		{[]string{"resources", "jobs", "j", "foo[bar]"}, dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("j"), dyn.Key("foo[bar]"))},
		{[]string{"sync", "include[0]"}, dyn.MustPathFromString("sync.include[0]")},
	}

	for _, tc := range tests {
		t.Run(strings.Join(tc.keys, "/"), func(t *testing.T) {
			assert.Equal(t, tc.expected, parsePythonPath(strings.Join(tc.keys, "."), tc.keys))
		})
	}
}

func TestFindPythonLocation_keyWithDotAndIndex(t *testing.T) {
	// databricks-bundles versions without path_keys write the key "a.b[0]" unescaped
	expected := diag.Location{File: "foo.py", Line: 1, Column: 2}
	locations := newPythonLocations()
	putPythonLocation(locations, parseJoinedPythonPath("resources.jobs.a.b[0]"), expected)

	actual, exists := findPythonLocation(locations, dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("a.b[0]")))

	assert.True(t, exists)
	assert.Equal(t, expected, actual)
}

func TestFindPythonLocation_keyWithEmptyPart(t *testing.T) {
	// job "a." must not be found at the location of job "a[0]"
	location := diag.Location{File: "foo.py", Line: 1, Column: 2}
	other := diag.Location{File: "foo.py", Line: 3, Column: 4}
	locations := newPythonLocations()
	putPythonLocation(locations, parseJoinedPythonPath("resources.jobs.a."), location)
	putPythonLocation(locations, parseJoinedPythonPath("resources.jobs.a[0]"), other)

	actual, exists := findPythonLocation(locations, dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("a.")))

	assert.True(t, exists)
	assert.Equal(t, location, actual)
}
