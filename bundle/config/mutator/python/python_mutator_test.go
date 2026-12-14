package python

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/logdiag"

	"github.com/databricks/cli/bundle/env"
	"github.com/stretchr/testify/require"

	"github.com/databricks/cli/libs/dyn"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/bitmap"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
)

func TestPythonMutator_Name_loadResources(t *testing.T) {
	mutator := PythonMutator(PythonMutatorPhaseLoadResources)

	assert.Equal(t, "PythonMutator(load_resources)", mutator.Name())
}

func TestPythonMutator_Name_applyMutators(t *testing.T) {
	mutator := PythonMutator(PythonMutatorPhaseApplyMutators)

	assert.Equal(t, "PythonMutator(apply_mutators)", mutator.Name())
}

func TestPythonMutator_loadResources(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "my_project")

	// the current directory is not the bundle root, venv_path is relative to the bundle root
	pythonPath := withFakeVEnv(t, filepath.Join(rootPath, ".venv"))

	b := loadYaml(t, "databricks.yml", `
experimental:
  python:
    resources: ["resources:load_resources"]
    venv_path: .venv
resources:
  jobs:
    job0:
      name: job_0
workspace: { current_user: { userName: test }}`)

	// set rootPath so that we can make absolute paths in diag.Location
	b.BundleRootPath = rootPath

	ctx := withProcessStub(
		t,
		b,
		[]string{
			pythonPath,
			"-m",
			"databricks.bundles.build",
			"--phase",
			"load_resources",
		},
		`{
			"experimental": {
				"python": {
					"resources": ["resources:load_resources"],
					"venv_path": ".venv"
				}
			},
			"resources": {
				"jobs": {
					"job0": {
						name: "job_0"
					},
					"job1": {
						name: "job_1"
					},
				},
				"pipelines": {
					"pipeline0": {
						name: "pipeline_0"
					},
				}
			},
			"workspace": {
				"current_user": {
					"userName": "test"
				}
			}
		}`,
		`{"severity": "warning", "summary": "job doesn't have any tasks", "location": {"file": "src/examples/file.py", "line": 10, "column": 5}}`,
		`{"path": "resources.jobs.job0", "file": "src/examples/job0.py", "line": 3, "column": 5}
		{"path": "resources.jobs.job1", "file": "src/examples/job1.py", "line": 5, "column": 7}
		{"path": "resources.pipelines.pipeline0", "file": "src/examples/pipeline0.py", "line": 7, "column": 9}`,
	)

	mutator := PythonMutator(PythonMutatorPhaseLoadResources)
	diags := bundle.Apply(ctx, b, mutator)

	assert.NoError(t, diags.Error())

	assert.ElementsMatch(t, []string{"job0", "job1"}, slices.Collect(maps.Keys(b.Config.Resources.Jobs)))

	if job0, ok := b.Config.Resources.Jobs["job0"]; ok {
		assert.Equal(t, "job_0", job0.Name)
	}

	if job1, ok := b.Config.Resources.Jobs["job1"]; ok {
		assert.Equal(t, "job_1", job1.Name)
	}

	if pipeline0, ok := b.Config.Resources.Jobs["pipeline0"]; ok {
		assert.Equal(t, "pipeline_0", pipeline0.Name)
	}

	// The added resources are recorded in the bitmap; pipelines exist only in Python.
	bits, err := b.Bitmap.Bits(struct{}{})
	require.NoError(t, err)
	text := bitmap.Text(bitmap.EmbeddedSchema(), bits, bitmap.ContextFullBundle)
	assert.Contains(t, text, "P   resources.pipelines")
	assert.Contains(t, text, "P   resources.pipelines.*.name")

	// output of locations.json should be applied to underlying dyn.Value
	err = b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		// location is databricks.yml, because output contains resource as-is
		jobName0, err := dyn.GetByPath(v, dyn.MustPathFromString("resources.jobs.job0.name"))
		require.NoError(t, err)
		assert.Equal(t, []diag.Location{
			{
				File:   "databricks.yml",
				Line:   9,
				Column: 13,
			},
		}, jobName0.Locations())

		jobName1, err := dyn.GetByPath(v, dyn.MustPathFromString("resources.jobs.job1.name"))
		require.NoError(t, err)
		assert.Equal(t, []diag.Location{
			{
				File:   filepath.Join(rootPath, "src/examples/job1.py"),
				Line:   5,
				Column: 7,
			},
		}, jobName1.Locations())

		pipelineName0, err := dyn.GetByPath(v, dyn.MustPathFromString("resources.pipelines.pipeline0.name"))
		require.NoError(t, err)
		assert.Equal(t, []diag.Location{
			{
				File:   filepath.Join(rootPath, "src/examples/pipeline0.py"),
				Line:   7,
				Column: 9,
			},
		}, pipelineName0.Locations())

		return v, nil
	})
	assert.NoError(t, err)

	assert.Len(t, diags, 1)
	assert.Equal(t, "job doesn't have any tasks", diags[0].Summary)
	assert.Equal(t, []diag.Location{
		{
			File:   "src/examples/file.py",
			Line:   10,
			Column: 5,
		},
	}, diags[0].Locations)
}

func TestPythonMutator_applyMutators(t *testing.T) {
	pythonPath := withFakeVEnv(t, ".venv")
	b := loadYaml(t, "databricks.yml", `
experimental:
  python:
    venv_path: .venv
    mutators:
      - "mutators:add_description"
resources:
  jobs:
    job0:
      name: job_0`)

	ctx := withProcessStub(
		t,
		b,
		[]string{
			pythonPath,
			"-m",
			"databricks.bundles.build",
			"--phase",
			"apply_mutators",
		},
		`{
			"experimental": {
				"python": {
					"venv_path": ".venv",
					"mutators": ["mutators:add_description"]
				}
			},
			"resources": {
				"jobs": {
					"job0": {
						name: "job_0",
						description: "my job"
					}
				}
			}
		}`, "", "")

	mutator := PythonMutator(PythonMutatorPhaseApplyMutators)
	diag := bundle.Apply(ctx, b, mutator)

	assert.NoError(t, diag.Error())

	assert.ElementsMatch(t, []string{"job0"}, slices.Collect(maps.Keys(b.Config.Resources.Jobs)))
	assert.Equal(t, "job_0", b.Config.Resources.Jobs["job0"].Name)
	assert.Equal(t, "my job", b.Config.Resources.Jobs["job0"].Description)

	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		// 'name' wasn't changed, so it keeps its location
		name, err := dyn.GetByPath(v, dyn.MustPathFromString("resources.jobs.job0.name"))
		require.NoError(t, err)
		assert.Equal(t, "databricks.yml", name.Location().File)

		// 'description' was updated by Python code and has location of generated file until
		// we implement source maps
		description, err := dyn.GetByPath(v, dyn.MustPathFromString("resources.jobs.job0.description"))
		require.NoError(t, err)

		expectedVirtualPath, err := filepath.Abs(generatedFileName)
		require.NoError(t, err)
		assert.Equal(t, expectedVirtualPath, description.Location().File)

		return v, nil
	})
	assert.NoError(t, err)

	// The field the mutator set on a YAML resource is recorded in the bitmap.
	bits, err := b.Bitmap.Bits(struct{}{})
	require.NoError(t, err)
	assert.Contains(t, bitmap.Text(bitmap.EmbeddedSchema(), bits, bitmap.ContextFullBundle), "P   resources.jobs.*.description")
}

func TestPythonConfigSection(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		expected protos.PydabsConfigSection
	}{
		{"none", `bundle: {name: test}`, protos.PydabsConfigSectionUnspecified},
		{"both", `
python: {resources: ["resources:load"]}
experimental: {python: {resources: ["resources:load"]}}`, protos.PydabsConfigSectionBoth},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, pythonConfigSection(loadYaml(t, "databricks.yml", tc.yaml)))
		})
	}
}

func TestPythonMutator_badOutput(t *testing.T) {
	pythonPath := withFakeVEnv(t, ".venv")
	b := loadYaml(t, "databricks.yml", `
experimental:
  python:
    venv_path: .venv
    resources:
      - "resources:load_resources"
resources:
  jobs:
    job0:
      name: job_0`)

	ctx := withProcessStub(
		t,
		b,
		[]string{
			pythonPath,
			"-m",
			"databricks.bundles.build",
			"--phase",
			"load_resources",
		},
		`{
			"resources": {
				"jobs": {
					"job0": {
						unknown_property: "my job"
					}
				}
			}
		}`, "", "")

	mutator := PythonMutator(PythonMutatorPhaseLoadResources)
	diag := bundle.Apply(ctx, b, mutator)

	assert.EqualError(t, diag.Error(), "unknown field: unknown_property")
}

func TestPythonMutator_duplicateKeyInOutput(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "my_project")
	pythonPath := withFakeVEnv(t, filepath.Join(rootPath, ".venv"))
	b := loadYaml(t, "databricks.yml", `
experimental:
  python:
    venv_path: .venv
    resources:
      - "resources:load_resources"
resources:
  jobs:
    job0:
      name: job_0`)
	b.BundleRootPath = rootPath

	// json.dump writes the keys 1 and "1" of one Python dict as the same string.
	ctx := withProcessStub(
		t,
		b,
		[]string{
			pythonPath,
			"-m",
			"databricks.bundles.build",
			"--phase",
			"load_resources",
		},
		`{
			"experimental": {"python": {"venv_path": ".venv", "resources": ["resources:load_resources"]}},
			"resources": {"jobs": {"job0": {"name": "job_0"}, "job1": {"name": "job_1", "tags": {"1": "x", "1": "y"}}}}
		}`, "",
		`{"path": "resources.jobs.job1", "file": "src/job1.py", "line": 3, "column": 5}`,
	)

	mutator := PythonMutator(PythonMutatorPhaseLoadResources)
	diags := bundle.Apply(ctx, b, mutator)

	require.NoError(t, diags.Error())
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Equal(t, diag.YAMLDuplicateKey, diags[0].ID)
	assert.Equal(t, `duplicate key "1"; the last value is used`, diags[0].Summary)
	assert.Equal(t, "resources.jobs.job1.tags.1", diags[0].Paths[0].String())
	require.Len(t, diags[0].Locations, 1)
	loc := diags[0].Locations[0]
	assert.Equal(t, filepath.ToSlash(filepath.Join(rootPath, "src", "job1.py")), filepath.ToSlash(loc.File))
	assert.Equal(t, []int{3, 5}, []int{loc.Line, loc.Column})
	assert.True(t, b.Telemetry.YAMLDuplicateKeys)
	assert.Equal(t, map[string]string{"1": "y"}, b.Config.Resources.Jobs["job1"].Tags)
}

func TestPythonDuplicateKeyWarningsWithoutPythonLocation(t *testing.T) {
	// A Python mutator can write a duplicate into a job defined in YAML, which
	// has no Python location; the generated output is deleted, so drop it.
	diags := diag.Diagnostics{{
		ID:        diag.YAMLDuplicateKey,
		Severity:  diag.Warning,
		Locations: []diag.Location{{File: filepath.Join("root", generatedFileName), Line: 1, Column: 2}},
		Paths:     dyn.ToStructPaths(dyn.MustPathFromString("resources.jobs.job0.tags.1")),
	}}

	diags = pythonDuplicateKeyWarnings(diags, newPythonLocations())

	assert.Empty(t, diags[0].Locations)
	assert.Equal(t, `duplicate key "1"; the last value is used`, diags[0].Summary)
}

func TestPythonMutator_disabled(t *testing.T) {
	b := loadYaml(t, "databricks.yml", ``)

	ctx := t.Context()
	mutator := PythonMutator(PythonMutatorPhaseLoadResources)
	diag := bundle.Apply(ctx, b, mutator)

	assert.NoError(t, diag.Error())
}

func TestIsRelativeToBundleRoot(t *testing.T) {
	assert.True(t, isRelativeToBundleRoot(".venv"))
	assert.True(t, isRelativeToBundleRoot(filepath.Join("..", "venv")))
	assert.False(t, isRelativeToBundleRoot(t.TempDir()))

	if runtime.GOOS == "windows" {
		assert.False(t, isRelativeToBundleRoot(`\envs\venv`))
		assert.False(t, isRelativeToBundleRoot(`C:envs\venv`))
	}
}

func TestPythonMutator_venvNotFound(t *testing.T) {
	expectedError := fmt.Sprintf("failed to get Python interpreter path: can't find %q, check if virtualenv is created", interpreterPath("bad_path"))

	b := loadYaml(t, "databricks.yml", `
experimental:
  python:
    venv_path: bad_path
    resources:
      - "resources:load_resources"`)

	mutator := PythonMutator(PythonMutatorPhaseLoadResources)
	diag := bundle.Apply(t.Context(), b, mutator)

	assert.EqualError(t, diag.Error(), expectedError)
}

func TestGetOps_Python(t *testing.T) {
	actual, err := getOpts(&bundle.Bundle{
		Config: config.Root{
			Python: config.Python{
				VEnvPath: ".venv",
				Resources: []string{
					"resources:load_resources",
				},
			},
		},
	}, PythonMutatorPhaseLoadResources)

	assert.NoError(t, err)
	assert.Equal(t, opts{venvPath: ".venv", enabled: true, loadLocations: true}, actual)
}

func TestGetOps_ExperimentalPython(t *testing.T) {
	actual, err := getOpts(&bundle.Bundle{
		Config: config.Root{
			Experimental: &config.Experimental{
				Python: config.Python{
					VEnvPath: ".venv",
					Resources: []string{
						"resources:load_resources",
					},
				},
			},
		},
	}, PythonMutatorPhaseLoadResources)

	assert.NoError(t, err)
	assert.Equal(t, opts{venvPath: ".venv", enabled: true, loadLocations: true}, actual)
}

func TestGetOps_BothPythonEqual(t *testing.T) {
	actual, err := getOpts(&bundle.Bundle{
		Config: config.Root{
			Python: config.Python{
				VEnvPath: ".venv",
				Resources: []string{
					"resources:load_resources",
				},
			},
			Experimental: &config.Experimental{
				Python: config.Python{
					VEnvPath: ".venv",
					Resources: []string{
						"resources:load_resources",
					},
				},
			},
		},
	}, PythonMutatorPhaseLoadResources)

	assert.NoError(t, err)
	assert.Equal(t, opts{venvPath: ".venv", enabled: true, loadLocations: true}, actual)
}

func TestGetOps_BothPythonNotEqual(t *testing.T) {
	_, err := getOpts(&bundle.Bundle{
		Config: config.Root{
			Python: config.Python{
				VEnvPath: ".venv",
				Resources: []string{
					"resources:load_resources",
				},
			},
			Experimental: &config.Experimental{
				Python: config.Python{
					Resources: []string{
						"resources:load_resources",
					},
				},
			},
		},
	}, PythonMutatorPhaseLoadResources)

	assert.Error(t, err)
}

func TestGetOps_PyDABs(t *testing.T) {
	_, err := getOpts(&bundle.Bundle{
		Config: config.Root{
			Experimental: &config.Experimental{
				PyDABs: config.PyDABs{
					Enabled: new(true),
				},
			},
		},
	}, PythonMutatorPhaseLoadResources)

	assert.Error(t, err, "experimental/pydabs is deprecated, use python instead (https://docs.databricks.com/dev-tools/bundles/python)")
}

func TestGetOps_empty(t *testing.T) {
	actual, err := getOpts(&bundle.Bundle{}, PythonMutatorPhaseLoadResources)

	assert.NoError(t, err)
	assert.Equal(t, opts{enabled: false}, actual)
}

func TestApplyBackwardCompatibilityFixes(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Python: config.Python{
				VEnvPath: ".venv",
			},
		},
	}

	err := applyBackwardsCompatibilityFixes(b)

	assert.NoError(t, err)
	assert.Equal(t, config.Python{VEnvPath: ".venv"}, b.Config.Experimental.Python)
}

func TestApplyBackwardCompatibilityFixes_unchanged(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Python: config.Python{
				VEnvPath: ".venv",
			},
			Experimental: &config.Experimental{
				Python: config.Python{
					VEnvPath: "should_remain_unchanged",
				},
			},
		},
	}

	err := applyBackwardsCompatibilityFixes(b)

	assert.NoError(t, err)
	assert.Equal(t, config.Python{VEnvPath: "should_remain_unchanged"}, b.Config.Experimental.Python)
}

func TestLoadDiagnosticsFile_nonExistent(t *testing.T) {
	// this is an important behavior, see loadDiagnosticsFile docstring
	_, err := loadDiagnosticsFile("non_existent_file.json")

	assert.Error(t, err)
}

func TestInterpreterPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		assert.Equal(t, "venv\\Scripts\\python.exe", interpreterPath("venv"))
	} else {
		assert.Equal(t, "venv/bin/python3", interpreterPath("venv"))
	}
}

func TestStrictNormalize(t *testing.T) {
	// NB: there is no way to trigger diag.Error, so we don't test it

	type TestStruct struct {
		A int `json:"a"`
	}

	value := dyn.NewValue(map[string]dyn.Value{"A": dyn.NewValue("abc", nil)}, nil)

	_, diags := convert.Normalize(TestStruct{}, value)
	_, strictDiags := strictNormalize(TestStruct{}, value)

	assert.False(t, diags.HasError())
	assert.True(t, strictDiags.HasError())
}

func TestCreateCacheDir(t *testing.T) {
	testutil.CleanupEnvironment(t)

	t.Run("DATABRICKS_BUNDLE_TMP is set", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv(env.TempDirVariable, tempDir)

		cacheDir, cleanup, err := createCacheDir(t.Context(), loadYaml(t, "databricks.yml", ""))
		require.NoError(t, err)
		require.Equal(t, filepath.Join(tempDir, "default", "python"), cacheDir)

		cleanup()

		// user-specified directories are kept for inspection
		assert.DirExists(t, cacheDir)
	})

	t.Run("exact entrypoints with shared DATABRICKS_BUNDLE_TMP", func(t *testing.T) {
		tempDir := t.TempDir()
		rootDir := t.TempDir()
		t.Setenv(env.TempDirVariable, tempDir)
		for _, filename := range []string{"a.json", "b.yml"} {
			configFile := filepath.Join(rootDir, filename)
			require.NoError(t, os.WriteFile(configFile, []byte("{}"), 0o600))
			t.Setenv(env.RootVariable, configFile)
			ctx := logdiag.InitContext(t.Context())
			b := bundle.MustLoad(ctx)
			require.NotNil(t, b)
			require.Empty(t, b.Config.Bundle.Target)

			cacheDir, cleanup, err := createCacheDir(ctx, b)
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(tempDir, "entrypoints", filename+".d", "default", "python"), cacheDir)
			cleanup()
			assert.DirExists(t, cacheDir)
		}
	})

	t.Run("DATABRICKS_BUNDLE_TMP is not set", func(t *testing.T) {
		cacheDir, cleanup, err := createCacheDir(t.Context(), &bundle.Bundle{})
		require.NoError(t, err)
		require.DirExists(t, cacheDir)

		cleanup()

		assert.NoDirExists(t, cacheDir)
	})

	t.Run("empty DATABRICKS_BUNDLE_TMP is not set", func(t *testing.T) {
		t.Setenv(env.TempDirVariable, "")
		b := loadYaml(t, "databricks.json", `{"bundle":{"name":"test"}}`)
		projectDir := filepath.Dir(b.ConfigFilePath)
		t.Chdir(projectDir)
		cacheDir, cleanup, err := createCacheDir(t.Context(), b)
		require.NoError(t, err)
		require.DirExists(t, cacheDir)
		assert.NoDirExists(t, filepath.Join(projectDir, "entrypoints"))

		cleanup()

		assert.NoDirExists(t, cacheDir)
	})

	t.Run("conventional roots share cache before target selection", func(t *testing.T) {
		tempDir := t.TempDir()
		rootDir := t.TempDir()
		t.Setenv(env.TempDirVariable, tempDir)
		previous := filepath.Join(rootDir, "databricks.yml")
		require.NoError(t, os.WriteFile(previous, []byte(`{"bundle":{"name":"test"}}`), 0o600))
		for _, filename := range config.FileNames {
			configFile := filepath.Join(rootDir, filename)
			if previous != configFile {
				require.NoError(t, os.Rename(previous, configFile))
			}
			t.Setenv(env.RootVariable, configFile)
			ctx := logdiag.InitContext(t.Context())
			b := bundle.MustLoad(ctx)
			require.NotNil(t, b)
			require.Empty(t, b.Config.Bundle.Target)
			cacheDir, cleanup, err := createCacheDir(ctx, b)
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(tempDir, "default", "python"), cacheDir)
			assert.NoDirExists(t, filepath.Join(tempDir, "entrypoints"))
			cleanup()
			previous = configFile
		}
	})
}

func TestExplainProcessErr(t *testing.T) {
	stderr := "/home/test/.venv/bin/python3: Error while finding module specification for 'databricks.bundles.build' (ModuleNotFoundError: No module named 'databricks')\n"
	expected := `/home/test/.venv/bin/python3: Error while finding module specification for 'databricks.bundles.build' (ModuleNotFoundError: No module named 'databricks')

Explanation: 'databricks-bundles' library is not installed in the Python environment.

Ensure that 'databricks-bundles' is installed in Python environment:

  $ .venv/bin/pip install databricks-bundles

If using a virtual environment, ensure it is specified as the venv_path property in databricks.yml,
or activate the environment before running CLI commands:

  experimental:
    python:
      venv_path: .venv
`

	out := explainProcessErr(cmdio.MockDiscard(t.Context()), stderr)

	assert.Equal(t, expected, out)
}

func withProcessStub(t *testing.T, b *bundle.Bundle, args []string, output, diagnostics, locations string) context.Context {
	ctx := t.Context()
	ctx, stub := process.WithStub(ctx)

	t.Setenv(env.TempDirVariable, t.TempDir())

	// after we override env variable, we always get the same cache dir as mutator
	cacheDir, _, err := createCacheDir(ctx, b)
	require.NoError(t, err)

	inputPath := filepath.Join(cacheDir, "input.json")
	outputPath := filepath.Join(cacheDir, "output.json")
	locationsPath := filepath.Join(cacheDir, "locations.json")
	diagnosticsPath := filepath.Join(cacheDir, "diagnostics.json")

	stub.WithCallback(func(actual *exec.Cmd) error {
		_, err := os.Stat(inputPath)
		assert.NoError(t, err)

		require.Greater(t, len(actual.Args), len(args))
		require.Equal(t, args, actual.Args[:len(args)])

		actualInputPath := getArg(actual.Args, "--input")
		actualOutputPath := getArg(actual.Args, "--output")
		actualDiagnosticsPath := getArg(actual.Args, "--diagnostics")
		actualLocationsPath := getArg(actual.Args, "--locations")

		require.Equal(t, inputPath, actualInputPath)
		require.Equal(t, outputPath, actualOutputPath)
		require.Equal(t, diagnosticsPath, actualDiagnosticsPath)

		// locations is an optional argument
		if locations != "" {
			require.Equal(t, locationsPath, actualLocationsPath)

			err = os.WriteFile(locationsPath, []byte(locations), 0o600)
			require.NoError(t, err)
		}

		err = os.WriteFile(outputPath, []byte(output), 0o600)
		require.NoError(t, err)

		err = os.WriteFile(diagnosticsPath, []byte(diagnostics), 0o600)
		require.NoError(t, err)

		return nil
	})

	return ctx
}

func getArg(args []string, name string) string {
	for i := range args {
		if args[i] == name {
			return args[i+1]
		}
	}
	return ""
}

func loadYaml(t *testing.T, name, content string) *bundle.Bundle {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	v, diag := config.LoadFromBytes(name, []byte(content))

	if diag.Error() != nil {
		panic(diag.Error())
	}

	// Initialize records the loaded config in the bitmap before the Python mutator runs.
	b := &bundle.Bundle{
		ConfigFilePath: path,
		Config:         *v,
		Bitmap:         bitmap.NewBuilder(bitmap.EmbeddedSchema()),
	}
	b.Bitmap.Mark(v.Value())
	return b
}

// withFakeVEnv creates a fake virtual environment and returns the absolute path of its interpreter.
func withFakeVEnv(t *testing.T, venvPath string) string {
	t.Chdir(t.TempDir())

	interpreterPath := interpreterPath(venvPath)

	err := os.MkdirAll(filepath.Dir(interpreterPath), 0o755)
	if err != nil {
		panic(err)
	}

	err = os.WriteFile(interpreterPath, []byte(""), 0o755)
	if err != nil {
		panic(err)
	}

	err = os.WriteFile(filepath.Join(venvPath, "pyvenv.cfg"), []byte(""), 0o755)
	if err != nil {
		panic(err)
	}

	absInterpreterPath, err := filepath.Abs(interpreterPath)
	require.NoError(t, err)
	return absInterpreterPath
}

func interpreterPath(venvPath string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venvPath, "Scripts", "python.exe")
	} else {
		return filepath.Join(venvPath, "bin", "python3")
	}
}
