package aircmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeConfig writes content to a temp YAML file and returns its path.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// minimalConfig is the smallest valid config: the three required pieces.
const minimalConfig = `
experiment_name: my-run
command: python train.py
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: 1
`

func TestLoadDryRunConfigReportsMissingCommandAfterNullContainer(t *testing.T) {
	const config = `
experiment_name: my-run
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: 2
containers:
  - null
  - name: first
    comand: echo first
    ranks: [0]
    unity_catalog_image: main.training.image:v1
  - name: second
    ranks: [1]
    unity_catalog_image: main.training.image:v1
`
	_, err := loadDryRunConfig(t.Context(), writeConfigFile(t, "run.yaml", config), nil)
	require.ErrorContains(t, err, `unknown field "containers.comand"`)
	assert.ErrorContains(t, err, "containers[1].command is required")
	assert.NotContains(t, err.Error(), "containers[0].command is required")
}

func TestLoadDryRunConfigExplainsMisspelledContainerAndSnapshotFields(t *testing.T) {
	const config = `
experiment_name: my-run
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: 1
containers:
  - nme: first
    comand: echo first
    raks: [0]
    unity_catalog_iamge: main.training.image:v1
code_source:
  snapshot:
    root_pat: .
`
	_, err := loadDryRunConfig(t.Context(), writeConfigFile(t, "run.yaml", config), nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, `unknown field "containers.nme"; did you mean "name"?`)
	assert.ErrorContains(t, err, `unknown field "containers.comand"; did you mean "command"?`)
	assert.ErrorContains(t, err, `unknown field "containers.raks"; did you mean "ranks"?`)
	assert.ErrorContains(t, err, `unknown field "containers.unity_catalog_iamge"; did you mean "unity_catalog_image"?`)
	assert.ErrorContains(t, err, `unknown field "code_source.snapshot.root_pat"; did you mean "root_path"?`)
	assert.NotContains(t, err.Error(), "containers[0]")
	assert.NotContains(t, err.Error(), "root_path cannot be empty")
	assert.NotContains(t, err.Error(), "not assigned to a container")
}

func TestLoadDryRunConfigDefersRankBoundsUntilComputeIsValid(t *testing.T) {
	const config = `
experiment_name: my-run
compute:
  accelerator_type: GPU_8xH100
  num_accelerators: 10
containers:
  - name: first
    command: echo first
    ranks: [-1, 4]
    unity_catalog_image: main.training.image:v1
`
	path := writeConfigFile(t, "run.yaml", config)
	_, err := loadDryRunConfig(t.Context(), path, nil)
	require.ErrorContains(t, err, "must be a multiple of 8")
	assert.ErrorContains(t, err, "ranks contains -1, but ranks must be nonnegative")
	assert.NotContains(t, err.Error(), "ranks contains 4")
	assert.NotContains(t, err.Error(), "not assigned to a container")

	_, err = loadDryRunConfig(t.Context(), path, []string{"compute.num_accelerators=8"})
	require.ErrorContains(t, err, "ranks contains 4, but valid ranks for this compute are 0 through 0")
	assert.NotContains(t, err.Error(), "must be a multiple of 8")
}

func TestLoadDryRunConfigSharesHeadingForDuplicateAndUnknownKeys(t *testing.T) {
	config := minimalConfig + "experiment_name: duplicate\nunknown_key: true\n"
	_, err := loadDryRunConfig(t.Context(), writeConfigFile(t, "run.yaml", config), nil)
	require.ErrorContains(t, err, "unknown_key")
	assert.ErrorContains(t, err, "already defined")
	assert.Equal(t, 1, strings.Count(err.Error(), "invalid config"))
}

func TestLoadDryRunConfigStopsAfterDocumentDecodeError(t *testing.T) {
	const config = `
experiment_name: bad.name
command: echo smoke
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: invalid
environment:
  <<: not-a-mapping
`
	_, err := loadDryRunConfig(t.Context(), writeConfigFile(t, "run.yaml", config), nil)
	require.ErrorContains(t, err, "map merge requires map or sequence of maps as the value")
	assert.NotContains(t, err.Error(), "num_accelerators")
	assert.NotContains(t, err.Error(), "bad.name")
}

func TestLoadDryRunConfigReportsStrictMergeAndTypeErrors(t *testing.T) {
	const config = `
experiment_name: my-run
command: echo smoke
parameters:
  defaults: &defaults {unexpected: 1}
compute:
  <<: *defaults
  accelerator_type: GPU_1xH100
  num_accelerators: 1
timeout_minutes: invalid
`
	_, err := loadDryRunConfig(t.Context(), writeConfigFile(t, "run.yaml", config), nil)
	require.ErrorContains(t, err, "field unexpected not found")
	assert.ErrorContains(t, err, "line 10: timeout_minutes:")
}

func TestLoadRunConfig_Minimal(t *testing.T) {
	cfg, err := loadRunConfig(writeConfig(t, minimalConfig))
	require.NoError(t, err)
	assert.Equal(t, "my-run", cfg.ExperimentName)
	require.NotNil(t, cfg.Command)
	assert.Equal(t, "python train.py", *cfg.Command)
	require.NotNil(t, cfg.Compute)
	assert.Equal(t, "GPU_1xH100", cfg.Compute.AcceleratorType)
	assert.Equal(t, 1, cfg.Compute.NumAccelerators)
}

func TestLoadRunConfig_FullFeatured(t *testing.T) {
	cfg, err := loadRunConfig(writeConfig(t, `
experiment_name: full_run
command: |
  python train.py
  echo done
compute:
  accelerator_type: GPU_8xH100
  num_accelerators: 16
environment:
  dependencies:
    - torch==2.3.0
    - numpy
  version: 5
env_variables:
  FOO: bar
secrets:
  HF_TOKEN: my_scope/hf_token
code_source:
  type: snapshot
  snapshot:
    root_path: project_root/src
    remote_volume: /Volumes/main/default/code
    git:
      branch: main
    include_paths:
      - src
      - configs/train.yaml
max_retries: 5
timeout_minutes: 120
idempotency_token: abc-123
mlflow_run_name: full_run_v2
mlflow_experiment_directory: /Workspace/Users/me/exp
usage_policy_name: my-policy
permissions:
  - group_name: users
    level: CAN_VIEW
  - user_name: alice@example.com
    level: CAN_MANAGE
`))
	require.NoError(t, err)
	assert.Equal(t, gpuType8xH100, gpuType(cfg.Compute.AcceleratorType))
	require.NotNil(t, cfg.Environment)
	assert.True(t, cfg.Environment.Dependencies.set)
	assert.Equal(t, []string{"torch==2.3.0", "numpy"}, cfg.Environment.Dependencies.list)
	assert.True(t, cfg.Environment.Version.set)
	assert.Equal(t, "5", cfg.Environment.Version.raw)
	require.NotNil(t, cfg.CodeSource)
	require.NotNil(t, cfg.CodeSource.Snapshot)
	require.NotNil(t, cfg.CodeSource.Snapshot.Git)
	require.NotNil(t, cfg.CodeSource.Snapshot.Git.Branch)
	assert.Equal(t, "main", *cfg.CodeSource.Snapshot.Git.Branch)
	assert.Len(t, cfg.Permissions, 2)
}

func TestLoadRunConfig_CodeSourceShapes(t *testing.T) {
	tests := []struct {
		name string
		yaml string
	}{
		{"flattened", "code_source:\n  root_path: src\n"},
		{"flattened with type", "code_source:\n  type: snapshot\n  root_path: src\n"},
		{"nested", "code_source:\n  snapshot:\n    root_path: src\n"},
		{"nested with type", "code_source:\n  type: snapshot\n  snapshot:\n    root_path: src\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadRunConfig(writeConfig(t, minimalConfig+tt.yaml))
			require.NoError(t, err)
			require.NotNil(t, cfg.CodeSource.Snapshot)
			assert.Equal(t, "src", cfg.CodeSource.Snapshot.RootPath)
			assert.Nil(t, cfg.CodeSource.LegacySnapshot)
		})
	}
}

func TestLoadRunConfig_CodeSourceErrors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		errFrag string
	}{
		{"empty", "code_source: {}\n", "requires snapshot configuration"},
		{"type only", "code_source:\n  type: snapshot\n", "requires snapshot configuration"},
		{"empty type", "code_source:\n  type: \"\"\n  root_path: src\n", "cannot be empty; omit it to use snapshot"},
		{"null type", "code_source:\n  type: null\n  root_path: src\n", "cannot be empty; omit it to use snapshot"},
		{"unsupported type", "code_source:\n  type: git\n  root_path: src\n", "must be 'snapshot'"},
		{"mixed shapes", "code_source:\n  root_path: src\n  snapshot:\n    root_path: src\n", "remove the 'snapshot' wrapper and place all fields directly under code_source"},
		{"mixed with null snapshot", "code_source:\n  root_path: src\n  snapshot: null\n", "remove the 'snapshot' wrapper and place all fields directly under code_source"},
		{"flattened error path", "code_source:\n  root_path: \"\"\n", "code_source.root_path cannot be empty"},
		{"nested error path", "code_source:\n  snapshot:\n    root_path: \"\"\n", "code_source.snapshot.root_path cannot be empty"},
		{"null snapshot", "code_source:\n  snapshot: null\n", "code_source.snapshot.root_path cannot be empty"},
		{"unknown flattened field", "code_source:\n  root_path: src\n  bogus: true\n", `unknown field "code_source.bogus"`},
		{"unknown nested field", "code_source:\n  snapshot:\n    root_path: src\n    bogus: true\n", `unknown field "code_source.snapshot.bogus"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadRunConfig(writeConfig(t, minimalConfig+tt.yaml))
			require.ErrorContains(t, err, tt.errFrag)
		})
	}
}

// TestLoadRunConfigUnityCatalogImage covers parsing environment.unity_catalog_image,
// which is mutually exclusive with dependencies/version.
func TestLoadRunConfigUnityCatalogImage(t *testing.T) {
	cfg, err := loadRunConfig(writeConfig(t, minimalConfig+`
environment:
  unity_catalog_image: main.air.training:prod
`))
	require.NoError(t, err)
	require.NotNil(t, cfg.Environment)
	assert.Equal(t, "main.air.training:prod", cfg.Environment.UnityCatalogImage)
}

func TestLoadRunConfigContainers(t *testing.T) {
	cfg, err := loadRunConfig(writeConfig(t, `
experiment_name: roles
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: 4
containers:
  - name: inference
    command: python infer.py
    ranks: [0, 1]
    unity_catalog_image: main.ml.inference:v1
    environment_variables:
      variables:
        MODEL_NAME: llama
        HF_TOKEN: '{{secrets/research/hf_token}}'
  - name: dataproc
    command: python dataproc.py
    ranks: [2, 3]
    unity_catalog_image: main.ml.dataproc:v2
`))
	require.NoError(t, err)
	require.Nil(t, cfg.Command)
	require.Len(t, cfg.Containers, 2)
	assert.Equal(t, []int{0, 1}, cfg.Containers[0].Ranks)
	assert.Equal(t, "llama", cfg.Containers[0].EnvironmentVariables.Variables["MODEL_NAME"])
}

func TestMultiImageExample(t *testing.T) {
	cfg, err := loadRunConfig("examples/multi-image-example.yaml")
	require.NoError(t, err)
	assert.Equal(t, "qwen_grpo_multi_image", cfg.ExperimentName)
	assert.Len(t, cfg.Containers, 2)
}

func TestLoadRunConfigContainerNames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid bool
	}{
		{"a", true},
		{"trainer1", true},
		{"data-proc", true},
		{"a--b", true},
		{strings.Repeat("a", 17), true},
		{strings.Repeat("a", 32), true},
		{"", false},
		{"Trainer", false},
		{"data_proc", false},
		{"_trainer", false},
		{"1trainer", false},
		{"-trainer", false},
		{"trainer-", false},
		{"data.proc", false},
		{"data proc", false},
		{strings.Repeat("a", 33), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadRunConfig(writeConfig(t, fmt.Sprintf(`
experiment_name: roles
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: 1
containers:
  - name: %q
    command: echo train
    ranks: [0]
    unity_catalog_image: main.ml.trainer:v1
`, tc.name)))
			if tc.valid {
				require.NoError(t, err)
				assert.Equal(t, tc.name, cfg.Containers[0].Name)
			} else {
				require.ErrorContains(t, err, "containers[0].name must start with a lowercase letter")
			}
		})
	}
}

func TestLoadRunConfigContainerValidation(t *testing.T) {
	base := `
experiment_name: roles
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: 2
containers:
  - name: first
    command: echo first
    ranks: [0]
    unity_catalog_image: main.ml.first:v1
  - name: second
    command: echo second
    ranks: [%s]
    unity_catalog_image: main.ml.second:v1
`
	for _, tc := range []struct {
		name    string
		rank    string
		wantErr string
	}{
		{"overlap", "0", "rank 0 is assigned to both"},
		{"out of range", "2", "valid ranks for this compute are 0 through 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadRunConfig(writeConfig(t, fmt.Sprintf(base, tc.rank)))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}

	_, err := loadRunConfig(writeConfig(t, strings.Replace(base, "ranks: [%s]", "ranks: []", 1)))
	require.ErrorContains(t, err, "ranks must contain at least one rank")
}

// TestLoadRunConfig_PolymorphicFields exercises the str|int and bool|str unions
// decoded by custom UnmarshalYAML.
func TestLoadRunConfig_PolymorphicFields(t *testing.T) {
	t.Run("git remote as bool true is rejected", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+`
code_source:
  type: snapshot
  snapshot:
    root_path: .
    git:
      branch: main
      remote: true
`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "git.remote is no longer supported")
	})

	t.Run("git remote defaults to false when unset", func(t *testing.T) {
		cfg, err := loadRunConfig(writeConfig(t, minimalConfig+`
code_source:
  type: snapshot
  snapshot:
    root_path: .
    git:
      commit: deadbeef
`))
		require.NoError(t, err)
		assert.False(t, cfg.CodeSource.Snapshot.Git.Remote.truthy())
	})
}

func TestLoadRunConfig_UnknownFieldRejected(t *testing.T) {
	tests := []struct {
		name    string
		extra   string
		errFrag string
	}{
		{"top-level typo", "extra_field: nope\n", "extra_field"},
		// priority was intentionally dropped from the schema (pool-only concept).
		{"dropped priority field", "priority: 100\n", "priority"},
		// _bases_ composition is not yet ported, so it surfaces as unknown.
		{"unported _bases_", "_bases_: [base.yaml]\n", "_bases_"},
		{"nested typo", "environment:\n  bogus: 1\n", "bogus"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadRunConfig(writeConfig(t, minimalConfig+tt.extra))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errFrag)
		})
	}
}

func TestLoadRunConfig_ErrorLineNumbersUseSource(t *testing.T) {
	path := writeConfig(t, `# first comment
# second comment
experiment_name: smoke
command: echo hi
compute:
  accelerator_type: GPU_1xH100
  num_accelerators: 1
unknown_field: true
`)

	t.Run("without overrides", func(t *testing.T) {
		_, err := loadRunConfig(path)
		require.ErrorContains(t, err, `line 8: unknown field "unknown_field"`)
	})

	t.Run("with overrides", func(t *testing.T) {
		_, err := loadRunConfigWithOverrides(t.Context(), path, []string{"compute.num_accelerators=2"})
		require.ErrorContains(t, err, `line 8: unknown field "unknown_field"`)
	})
}

func TestLoadRunConfig_UnknownFieldErrors(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{
			"top-level typo suggests the field",
			minimalConfig + "environmnt:\n  dependencies: [numpy]\n",
			`line 7: unknown field "environmnt"; did you mean "environment"? Run "databricks air run -h config" for the list of fields`,
		},
		{
			"nested typo names the path and its parent's help",
			"experiment_name: r\ncommand: x\ncompute:\n  acclerator_type: GPU_1xH100\n  num_accelerators: 1\n",
			`line 4: unknown field "compute.acclerator_type"; did you mean "accelerator_type"? Run "databricks air run -h config.compute" for the list of fields`,
		},
		{
			"no close match omits the suggestion",
			minimalConfig + "zzz: true\n",
			`line 7: unknown field "zzz"; run "databricks air run -h config" for the list of fields`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.yaml)
			_, err := loadRunConfig(path)
			require.EqualError(t, err, "invalid config "+path+": "+tt.want)
		})
	}

	t.Run("several unknown fields are all reported", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+"environmnt: {}\nzzz: true\n"))
		require.ErrorContains(t, err, `line 7: unknown field "environmnt"`)
		require.ErrorContains(t, err, `line 8: unknown field "zzz"`)
		assert.NotContains(t, err.Error(), "aircmd")
	})

	t.Run("list elements and hidden parents resolve", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+"code_source:\n  snapshot:\n    root_path: src\n    remote_volum: /Volumes/a/b/c\n"))
		require.ErrorContains(t, err, `unknown field "code_source.snapshot.remote_volum"; did you mean "remote_volume"? Run "databricks air run -h config.code_source" for the list of fields`)
	})

	t.Run("list elements resolve against the element schema", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+"containers:\n  - name: a\n    comand: x\n"))
		require.ErrorContains(t, err, `line 9: unknown field "containers.comand"; did you mean "command"? Run "databricks air run -h config.containers" for the list of fields`)
	})

	t.Run("help stays at the nearest documented ancestor below a hidden field", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+"code_source:\n  snapshot:\n    root_path: src\n    git:\n      brnch: main\n"))
		require.ErrorContains(t, err, `unknown field "code_source.snapshot.git.brnch"; did you mean "branch"? Run "databricks air run -h config.code_source" for the list of fields`)
	})

	// The schema check must leave aliases to the decoder: following one that
	// points at its own ancestor never terminates.
	for name, extra := range map[string]string{
		"string list":  "code_source:\n  root_path: src\n  include_paths: &p [a, *p]\n",
		"object list":  "containers: &c [*c]\n",
		"free-form":    "parameters: &p [*p]\n",
		"nested lists": "containers: [[{comand: x}]]\n",
	} {
		t.Run("decoder reports "+name, func(t *testing.T) {
			_, err := loadRunConfig(writeConfig(t, minimalConfig+extra))
			require.ErrorContains(t, err, "cannot construct")
		})
	}

	t.Run("decoder reports a mapping that merges itself", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+"code_source: &c\n  root_path: src\n  <<: *c\n"))
		require.ErrorContains(t, err, "cyclic merge alias")
	})

	t.Run("unknown keys pulled in by a merge are left to the decoder", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+"x-base: &b\n  root_path: src\ncode_source:\n  <<: *b\n"))
		require.ErrorContains(t, err, `line 7: unknown field "x-base"; run "databricks air run -h config" for the list of fields`)
	})

	t.Run("free-form maps accept any key", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, minimalConfig+"parameters:\n  environmnt: 1\n  nested:\n    zzz: 2\n"))
		require.NoError(t, err)
	})
}

func TestLoadRunConfig_TabIndentation(t *testing.T) {
	path := writeConfig(t, "experiment_name: r\ncommand: x\ncompute:\n\taccelerator_type: GPU_1xA10\n")
	_, err := loadRunConfig(path)
	// air run keeps the parser's message: the tab hint is for register and serve.
	require.EqualError(t, err, "invalid config "+path+": yaml: line 4: found character that cannot start any token")
}

func TestClosestConfigField(t *testing.T) {
	tests := []struct {
		name       string
		field      string
		candidates []string
		want       string
	}{
		{
			name:       "an edit away keeps its suggestion",
			field:      "engin",
			candidates: []string{"engine", "model_source", "uc_model"},
			want:       "engine",
		},
		{
			name:       "the renamed pool selector keeps its suggestion",
			field:      "pool_id",
			candidates: []string{"accelerator_pool_id", "num_accelerators"},
			want:       "accelerator_pool_id",
		},
		{
			name:       "a shortened name is not an edit away",
			field:      "endpoint",
			candidates: []string{"endpoint_name", "uc_model"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := closestConfigField(tt.field, tt.candidates)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != "", ok)
		})
	}
}

// TestSuggestConfigField checks that a key made of whole "_" parts of a field is
// suggested only by register and serve. Run keeps its suggestions as they were.
func TestSuggestConfigField(t *testing.T) {
	serveFields := []string{"compute", "endpoint_name", "model_version", "uc_model"}
	registerFields := []string{"engine", "model_source", "uc_model"}
	runFields := []string{"env_variables", "environment", "timeout_minutes"}
	tests := []struct {
		name       string
		field      string
		candidates []string
		command    string
		want       string
	}{
		{
			name:       "a shortened name suggests the field it starts",
			field:      "endpoint",
			candidates: serveFields,
			command:    serveCommandPath,
			want:       "endpoint_name",
		},
		{
			name:       "a name that is the end of a field suggests it",
			field:      "source",
			candidates: registerFields,
			command:    registerCommandPath,
			want:       "model_source",
		},
		{
			name:       "a name in the middle of a field suggests it",
			field:      "b",
			candidates: []string{"a_b_c", "compute"},
			command:    serveCommandPath,
			want:       "a_b_c",
		},
		{
			name:       "a name in two fields gives no suggestion on serve",
			field:      "model",
			candidates: serveFields,
			command:    serveCommandPath,
		},
		{
			name:       "a name in two fields gives no suggestion on register",
			field:      "model",
			candidates: registerFields,
			command:    registerCommandPath,
		},
		{
			name:       "parts that are not in a row give no suggestion",
			field:      "a_c",
			candidates: []string{"a_b_c"},
			command:    serveCommandPath,
		},
		{
			name:       "a longer name than any field gives no suggestion",
			field:      "model_version_identifier",
			candidates: serveFields,
			command:    serveCommandPath,
		},
		{
			name:       "a name that is part of a longer word gives no suggestion",
			field:      "endpoints",
			candidates: serveFields,
			command:    serveCommandPath,
		},
		{
			name:       "run gives no part suggestion",
			field:      "env",
			candidates: runFields,
			command:    runCommandPath,
		},
		{
			name:       "run keeps timeout unsuggested",
			field:      "timeout",
			candidates: runFields,
			command:    runCommandPath,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := suggestConfigField(tt.field, tt.candidates, tt.command)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != "", ok)
		})
	}
}

// TestLoadRunConfig_UnknownFieldSuggestionsUnchanged pins that run gets no suggestion
// by parts: its unknown keys get only the suggestions they had.
func TestLoadRunConfig_UnknownFieldSuggestionsUnchanged(t *testing.T) {
	_, err := loadRunConfig(writeConfig(t, minimalConfig+"timeout: 5\n"))
	require.ErrorContains(t, err, `line 7: unknown field "timeout"; run "databricks air run -h config" for the list of fields`)
	assert.NotContains(t, err.Error(), "did you mean")

	_, err = loadRunConfig(writeConfig(t, minimalConfig+"env: x\n"))
	require.ErrorContains(t, err, `line 7: unknown field "env"; run "databricks air run -h config" for the list of fields`)
	assert.NotContains(t, err.Error(), "did you mean")
}

func TestLoadRunConfig_Errors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		errFrag string
	}{
		{
			"missing experiment_name",
			"command: x\ncompute:\n  accelerator_type: GPU_1xH100\n  num_accelerators: 1\n",
			"experiment_name cannot be empty",
		},
		{
			"experiment_name bad chars",
			"experiment_name: my.run\ncommand: x\ncompute:\n  accelerator_type: GPU_1xH100\n  num_accelerators: 1\n",
			"invalid experiment_name",
		},
		{
			"missing compute",
			"experiment_name: r\ncommand: x\n",
			"compute: section is required",
		},
		{
			"missing command",
			"experiment_name: r\ncompute:\n  accelerator_type: GPU_1xH100\n  num_accelerators: 1\n",
			"command is required",
		},
		{
			"bad gpu type",
			"experiment_name: r\ncommand: x\ncompute:\n  accelerator_type: a100\n  num_accelerators: 1\n",
			`compute.accelerator_type: "a100" is not a recognized accelerator type. Run 'databricks air run -h config.compute'`,
		},
		{
			"num_accelerators not a multiple",
			"experiment_name: r\ncommand: x\ncompute:\n  accelerator_type: GPU_8xH100\n  num_accelerators: 3\n",
			"must be a multiple of 8",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadRunConfig(writeConfig(t, tt.yaml))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errFrag)
		})
	}
}

// TestRunConfigValidate_FieldRules unit-tests validation rules directly, away
// from YAML decoding, to keep each rule's failure mode explicit.
func TestRunConfigValidate_FieldRules(t *testing.T) {
	str := func(s string) *string { return &s }
	intp := func(i int) *int { return &i }
	base := func() *runConfig {
		return &runConfig{
			ExperimentName: "r",
			Command:        str("x"),
			Compute:        &computeConfig{AcceleratorType: "GPU_1xH100", NumAccelerators: 1},
		}
	}

	tests := []struct {
		name    string
		mutate  func(c *runConfig)
		errFrag string
	}{
		{"ok baseline", func(c *runConfig) {}, ""},
		{"empty command", func(c *runConfig) { c.Command = str("   ") }, "command cannot be empty"},
		{"negative max_retries", func(c *runConfig) { c.MaxRetries = intp(-1) }, "max_retries must be >= 0"},
		{"zero timeout", func(c *runConfig) { c.TimeoutMinutes = intp(0) }, "timeout_minutes must be >= 1"},
		{"empty idempotency", func(c *runConfig) { c.IdempotencyToken = str("  ") }, "idempotency_token cannot be empty"},
		{"long idempotency", func(c *runConfig) { c.IdempotencyToken = str(string(make([]byte, 65))) }, "64 characters or less"},
		{"bad mlflow_run_name", func(c *runConfig) { c.MLflowRunName = str("bad name") }, "invalid mlflow_run_name"},
		{"bad experiment dir", func(c *runConfig) { c.MLflowExperimentDirectory = str("/Users/me") }, "must start with '/Workspace'"},
		{"artifact volume path normalizes", func(c *runConfig) { c.MLflowArtifactLocation = str(" /Volumes/main/default/artifacts ") }, ""},
		{"empty artifact location", func(c *runConfig) { c.MLflowArtifactLocation = str(" ") }, "mlflow_artifact_location cannot be empty"},
		{"non-dbfs artifact location", func(c *runConfig) { c.MLflowArtifactLocation = str("s3://bucket/path") }, "must be a dbfs: URI"},
		{"empty usage policy", func(c *runConfig) { c.UsagePolicyName = str(" ") }, "usage_policy_name must not be empty"},
		{"bad secret ref", func(c *runConfig) { c.Secrets = map[string]string{"T": "noslash"} }, "expected format 'scope/key'"},
		{"empty secret scope", func(c *runConfig) { c.Secrets = map[string]string{"T": "/key"} }, "scope and key cannot be empty"},
		{"env var and secret collide", func(c *runConfig) {
			c.EnvVariables = map[string]string{"TOK": "v"}
			c.Secrets = map[string]string{"TOK": "scope/key"}
		}, `"TOK" is set in both env_variables and secrets`},
		// Inline delivery (env_variables_delivery: jobs_api) carries the stricter
		// scheduler-side limits; the default sidecar delivery is unchanged.
		{"jobs_api delivery ok", func(c *runConfig) {
			c.EnvVariablesDelivery = envDeliveryJobsAPI
			c.EnvVariables = map[string]string{"LOG_LEVEL": "debug"}
		}, ""},
		{"sidecar delivery ignores inline limits", func(c *runConfig) {
			c.EnvVariables = map[string]string{"my_var": strings.Repeat("a", 513)}
		}, ""},
		{"jobs_api too many variables", func(c *runConfig) {
			env := map[string]string{}
			for i := range 20 {
				env[fmt.Sprintf("V%02d", i)] = "v"
			}
			c.EnvVariables = env
			c.EnvVariablesDelivery = envDeliveryJobsAPI
		}, "at most 19 variables"},
		{"jobs_api long value", func(c *runConfig) {
			c.EnvVariables = map[string]string{"BIG": strings.Repeat("a", 513)}
			c.EnvVariablesDelivery = envDeliveryJobsAPI
		}, "at most 512 characters"},
		{"jobs_api lowercase name", func(c *runConfig) {
			c.EnvVariables = map[string]string{"my_var": "v"}
			c.EnvVariablesDelivery = envDeliveryJobsAPI
		}, "must match ^[A-Z][A-Z0-9_]*$"},
		{"jobs_api long name", func(c *runConfig) {
			c.EnvVariables = map[string]string{strings.Repeat("A", 64): "v"}
			c.EnvVariablesDelivery = envDeliveryJobsAPI
		}, "at most 63 characters"},
		{"jobs_api secret reference value", func(c *runConfig) {
			c.EnvVariables = map[string]string{"TOKEN": "{{secrets/scope/key}}"}
			c.EnvVariablesDelivery = envDeliveryJobsAPI
		}, "use secrets: instead"},
		{"bad delivery value", func(c *runConfig) { c.EnvVariablesDelivery = "inline" }, "env_variables_delivery must be 'sidecar' or 'jobs_api', got \"inline\""},
		{"long mlflow_run_name", func(c *runConfig) { c.MLflowRunName = str(strings.Repeat("a", 101)) }, "100 characters or less"},
		{"usage policy name and id", func(c *runConfig) {
			c.UsagePolicyName = str("p")
			c.UsagePolicyID = str("id")
		}, "mutually exclusive"},
		{"empty usage_policy_id", func(c *runConfig) { c.UsagePolicyID = str("  ") }, "usage_policy_id must not be empty"},
		{"non-uuid usage_policy_id", func(c *runConfig) { c.UsagePolicyID = str("policy-uuid") }, "usage_policy_id must be a UUID"},
		// A name pasted into the id field gets pointed at the right field.
		{"policy name in usage_policy_id", func(c *runConfig) { c.UsagePolicyID = str("team-a") }, "use usage_policy_name"},
		{"uuid usage_policy_id alone is ok", func(c *runConfig) { c.UsagePolicyID = str("12345678-90ab-cdef-1234-567890abcdef") }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := base()
			tt.mutate(c)
			err := c.validate()
			if tt.errFrag == "" {
				assert.NoError(t, err)
				if tt.name == "artifact volume path normalizes" {
					assert.Equal(t, "dbfs:/Volumes/main/default/artifacts", *c.MLflowArtifactLocation)
				}
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errFrag)
		})
	}
}

func TestEnvIngressDeliveryWarning(t *testing.T) {
	testCases := []struct {
		name     string
		delivery string
		env      map[string]string
		want     bool
	}{
		{"ingress variable with default delivery", "", map[string]string{aiRuntimeIngressEnvVar: "true"}, true},
		{"ingress variable trimmed and case-insensitive", "", map[string]string{aiRuntimeIngressEnvVar: " True "}, true},
		{"ingress variable with jobs_api delivery", envDeliveryJobsAPI, map[string]string{aiRuntimeIngressEnvVar: "true"}, false},
		{"ingress variable false", "", map[string]string{aiRuntimeIngressEnvVar: "false"}, false},
		{"no ingress variable", "", map[string]string{"LOG_LEVEL": "debug"}, false},
		{"no env variables", "", nil, false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &runConfig{EnvVariables: tc.env, EnvVariablesDelivery: tc.delivery}
			got := envIngressDeliveryWarning(cfg)
			if tc.want {
				assert.Contains(t, got, "does not enable AI Runtime native ingress")
				assert.Contains(t, got, "set env_variables_delivery: jobs_api")
			} else {
				assert.Empty(t, got)
			}
		})
	}
}

// TestEnvVariablesDeliveryHiddenFromHelp pins the option's visibility: it works
// but stays undocumented, so only people told about it (or warned by
// envIngressDeliveryWarning) find it.
func TestEnvVariablesDeliveryHiddenFromHelp(t *testing.T) {
	var overview strings.Builder
	require.NoError(t, writeConfigFieldHelp(&overview, configHelpRoot))
	assert.NotContains(t, overview.String(), "env_variables_delivery")

	// The existing hidden-field convention also rejects the explicit path, like
	// -h config.code_source.type.
	_, err := resolveConfigField("config.env_variables_delivery")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown config field")

	// The field still loads from YAML.
	cfg, err := loadRunConfig(writeConfig(t, `
experiment_name: exp
compute:
  accelerator_type: GPU_1xA10
  num_accelerators: 1
command: echo hi
env_variables:
  LOG_LEVEL: debug
env_variables_delivery: jobs_api
`))
	require.NoError(t, err)
	assert.True(t, cfg.deliversEnvVariablesInline())
}

func TestEnvironmentConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		env     environmentConfig
		errFrag string
	}{
		{
			"unity catalog image alone ok",
			environmentConfig{UnityCatalogImage: "main.air.training:prod"},
			"",
		},
		{
			"unity catalog image bad format",
			environmentConfig{UnityCatalogImage: "main.air.training"},
			"environment.unity_catalog_image must be in the format",
		},
		{
			"unity catalog image rejects surrounding whitespace",
			environmentConfig{UnityCatalogImage: " main.air.training:prod "},
			"environment.unity_catalog_image must be in the format",
		},
		{
			"unity catalog image with deps conflicts",
			environmentConfig{
				UnityCatalogImage: "main.air.training:prod",
				Dependencies:      dependencies{set: true, list: []string{"torch"}},
			},
			"not allowed: dependencies",
		},
		{
			"unity catalog image with version conflicts",
			environmentConfig{
				UnityCatalogImage: "main.air.training:prod",
				Version:           stringOrInt{set: true, raw: "5"},
			},
			"not allowed: version",
		},
		{
			"version without deps",
			environmentConfig{Version: stringOrInt{set: true, raw: "5"}},
			"",
		},
		{
			"version with empty deps",
			environmentConfig{
				Version:      stringOrInt{set: true, raw: "5"},
				Dependencies: dependencies{set: true, list: []string{}},
			},
			"",
		},
		{
			"version with inline deps ok",
			environmentConfig{
				Version:      stringOrInt{set: true, raw: "5"},
				Dependencies: dependencies{set: true, list: []string{"torch"}},
			},
			"",
		},
		{
			"version prefix normalizes",
			environmentConfig{
				Version:      stringOrInt{set: true, raw: "DATABRICKS_AI_V5"},
				Dependencies: dependencies{set: true, list: []string{"torch"}},
			},
			"",
		},
		{
			"non-numeric version rejected",
			environmentConfig{Version: stringOrInt{set: true, raw: "six"}},
			"unsupported client image version \"six\" in environment.version: version must be an integer, optionally prefixed with databricks_ai_v",
		},
		{
			"old databricks ai version rejected",
			environmentConfig{
				Version:      stringOrInt{set: true, raw: "databricks_ai_v4"},
				Dependencies: dependencies{set: true, list: []string{"torch"}},
			},
			"requires AI Runtime version 5 or higher",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.env.validate()
			if tt.errFrag == "" {
				assert.NoError(t, err)
				if tt.name == "version prefix normalizes" {
					assert.Equal(t, "databricks_ai_v5", tt.env.Version.raw)
				}
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errFrag)
		})
	}
}

func TestGitRefValidate(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name    string
		ref     gitRef
		errFrag string
	}{
		{"branch only ok", gitRef{Branch: str("main")}, ""},
		{"commit only ok", gitRef{Commit: str("abc123")}, ""},
		{"remote false is ok", gitRef{Branch: str("main"), Remote: gitRemote{set: true, enabled: false}}, ""},
		{"neither branch nor commit", gitRef{}, "must specify either 'branch' or 'commit'"},
		{"both branch and commit", gitRef{Branch: str("main"), Commit: str("abc")}, "mutually exclusive"},
		{"remote true rejected", gitRef{Branch: str("main"), Remote: gitRemote{set: true, enabled: true}}, "git.remote is no longer supported"},
		{"remote name rejected", gitRef{Branch: str("main"), Remote: gitRemote{set: true, isString: true, name: "origin"}}, "git.remote is no longer supported"},
		{"bad branch chars", gitRef{Branch: str("bad branch")}, "invalid git.branch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.ref.validate()
			if tt.errFrag == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errFrag)
		})
	}
}

func TestSnapshotSourceConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		snap    snapshotSourceConfig
		errFrag string
	}{
		{"ok", snapshotSourceConfig{RootPath: "src"}, ""},
		{"empty root_path", snapshotSourceConfig{RootPath: "  "}, "root_path cannot be empty"},
		{"bad volume", snapshotSourceConfig{RootPath: "src", RemoteVolume: new("/mnt/x")}, "must start with '/Volumes/'"},
		{"empty include list", snapshotSourceConfig{RootPath: "src", IncludePaths: []string{}}, "cannot be an empty list"},
		{"absolute include", snapshotSourceConfig{RootPath: "src", IncludePaths: []string{"/etc"}}, "must be relative"},
		{"traversal include", snapshotSourceConfig{RootPath: "src", IncludePaths: []string{"../x"}}, "'..' traversal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.snap.validate("code_source", false)
			if tt.errFrag == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errFrag)
		})
	}
}

func TestPermissionValidate(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name    string
		perm    permission
		errFrag string
	}{
		{"ok user", permission{UserName: str("alice@example.com"), Level: "CAN_VIEW"}, ""},
		{"no principal", permission{Level: "CAN_VIEW"}, "must be specified"},
		{"two principals", permission{UserName: str("a"), GroupName: str("g"), Level: "CAN_VIEW"}, "only one of"},
		{"empty principal", permission{UserName: str("  "), Level: "CAN_VIEW"}, "cannot be empty"},
		{"missing level", permission{GroupName: str("users")}, "'level' is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.perm.validate()
			if tt.errFrag == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errFrag)
		})
	}
}

func TestLoadRunConfig_FileErrors(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		_, err := loadRunConfig(filepath.Join(t.TempDir(), "nope.yaml"))
		assert.Error(t, err)
	})
	t.Run("empty file", func(t *testing.T) {
		_, err := loadRunConfig(writeConfig(t, ""))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is empty")
	})
}

func TestResolveConfigField(t *testing.T) {
	tests := []struct {
		name         string
		path         string
		wantPath     string
		wantType     string
		wantRequired string
	}{
		{"leaf", "config.compute.accelerator_type", "config.compute.accelerator_type", "string", "yes"},
		{"bare path", "compute.accelerator_type", "config.compute.accelerator_type", "string", "yes"},
		{"conditionally required", "config.command", "config.command", "string", "unless containers is set"},
		{"top-level required", "config.experiment_name", "config.experiment_name", "string", "yes"},
		{"int leaf", "config.max_retries", "config.max_retries", "int", ""},
		{"through a slice", "config.permissions.level", "config.permissions.level", "string", "when a grant is listed"},
		{"free-form map", "config.parameters", "config.parameters", "map of string to any", ""},
		{"flattened snapshot", "config.code_source.root_path", "config.code_source.root_path", "string", "when code_source is set"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field, err := resolveConfigField(tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.wantPath, field.path)
			assert.Equal(t, tt.wantType, field.typeName)
			assert.Equal(t, tt.wantRequired, field.required)
			assert.NotEmpty(t, field.help)
			assert.Empty(t, field.children)
		})
	}
}

// The union types are structs of unexported fields, so their type label comes
// from configTypeNames rather than reflection, and they must not be walked into.
func TestResolveConfigField_PolymorphicTypes(t *testing.T) {
	tests := []struct{ path, wantType string }{
		{"config.environment.dependencies", "list of strings"},
		{"config.environment.version", "string or int"},
		{"config.code_source.git.remote", "bool or string"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			field, err := resolveConfigField(tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.wantType, field.typeName)
			// A union must not be walked into as an object: its fields are unexported.
			assert.Empty(t, field.children)
		})
	}
}

func TestResolveConfigField_Containers(t *testing.T) {
	root, err := resolveConfigField("config")
	require.NoError(t, err)
	assert.Equal(t, "config", root.path)
	// Children are listed in declaration order, matching the schema.
	assert.Equal(t, "experiment_name", configLeafName(root.children[0].path))
	assert.Equal(t, "compute", configLeafName(root.children[1].path))

	// An empty path describes the whole schema, so `-h config` and a bare
	// prefix agree.
	bare, err := resolveConfigField("")
	require.NoError(t, err)
	assert.Equal(t, root.children, bare.children)

	compute, err := resolveConfigField("config.compute")
	require.NoError(t, err)
	assert.Equal(t, "object", compute.typeName)
	require.Len(t, compute.children, 4)
}

func TestResolveConfigField_Errors(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		wantParts []string
	}{
		{
			name:      "typo suggests the near match",
			path:      "config.compute.acclerator_type",
			wantParts: []string{`unknown config field "config.compute.acclerator_type"`, `did you mean "accelerator_type"?`, "accelerator_type, num_accelerators"},
		},
		{
			name:      "removed pool selector suggests new name",
			path:      "config.compute.pool_id",
			wantParts: []string{`unknown config field "config.compute.pool_id"`, `did you mean "accelerator_pool_id"?`},
		},
		{
			name:      "unknown top-level field lists siblings",
			path:      "config.bogus",
			wantParts: []string{`unknown config field "config.bogus"`, "experiment_name"},
		},
		{
			name:      "no suggestion when nothing is close",
			path:      "config.zzzzzzzzzzzz",
			wantParts: []string{`unknown config field "config.zzzzzzzzzzzz"`},
		},
		{
			name:      "free-form keys are not schema fields",
			path:      "config.parameters.learning_rate",
			wantParts: []string{`"config.parameters" holds user-defined keys`, `"learning_rate" is not part of the schema`},
		},
		{
			name:      "scalar has no sub-fields",
			path:      "config.command.foo",
			wantParts: []string{`"config.command" is not an object`, `no field "foo"`},
		},
		{
			name:      "nested typo reports the resolved prefix",
			path:      "config.code_source.rootpath",
			wantParts: []string{`unknown config field "config.code_source.rootpath"`, `did you mean "root_path"?`},
		},
		{
			name:      "legacy fields are hidden",
			path:      "config.code_source.snapshot",
			wantParts: []string{`unknown config field "config.code_source.snapshot"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveConfigField(tt.path)
			require.Error(t, err)
			for _, part := range tt.wantParts {
				assert.Contains(t, err.Error(), part)
			}
		})
	}

	// A distant name must not attract a suggestion.
	_, err := resolveConfigField("config.zzzzzzzzzzzz")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "did you mean")
}

func TestWriteConfigFieldHelp(t *testing.T) {
	var leaf strings.Builder
	require.NoError(t, writeConfigFieldHelp(&leaf, "config.compute.num_accelerators"))
	assert.Contains(t, leaf.String(), "config.compute.num_accelerators")
	assert.Contains(t, leaf.String(), "Type:     int")
	assert.Contains(t, leaf.String(), "Required: yes")

	var optional strings.Builder
	require.NoError(t, writeConfigFieldHelp(&optional, "config.timeout_minutes"))
	assert.Contains(t, optional.String(), "Required: no")

	var container strings.Builder
	require.NoError(t, writeConfigFieldHelp(&container, "config.compute"))
	assert.Contains(t, container.String(), "Fields:")
	assert.Contains(t, container.String(), "num_accelerators")
	// A container lists its fields rather than printing a type/required pair.
	assert.NotContains(t, container.String(), "Required:")
	assert.Contains(t, container.String(), `For details on a field, run "databricks air run -h config.compute.<field>".`)

	var environment strings.Builder
	require.NoError(t, writeConfigFieldHelp(&environment, "config.environment"))
	assert.Contains(t, environment.String(), "version              Managed environment to start from, e.g. 6 for the Standard environment or databricks_ai_v6 for the Databricks AI environment (default: 6).")

	var environmentVersion strings.Builder
	require.NoError(t, writeConfigFieldHelp(&environmentVersion, "config.environment.version"))
	assert.Contains(t, environmentVersion.String(), "The Databricks AI environment adds PyTorch, Transformers, and other ML libraries.")
	assert.Contains(t, environmentVersion.String(), "https://docs.databricks.com/aws/en/machine-learning/ai-runtime/develop-workloads/environment.md")

	// Top-level fields are listed under headings, most commonly needed first.
	var root strings.Builder
	require.NoError(t, writeConfigFieldHelp(&root, "config"))
	rootHelp := root.String()
	// Required fields lead their group even when declared later in the struct.
	assert.Contains(t, rootHelp, "  Workload:\n    experiment_name              (required) Name of the experiment.\n    compute                      (required) Which accelerators to run on and how many.\n    command                      (required unless containers is set) Shell command run with bash -euo pipefail to start the workload.\n    environment  ")
	headings := []string{"  Workload:", "  Execution:", "  MLflow tracking:", "  Access and cost attribution:"}
	last := -1
	for _, h := range headings {
		i := strings.Index(rootHelp, h)
		require.Greater(t, i, last, "heading %q is missing or out of order", h)
		last = i
	}
	assert.NotContains(t, rootHelp, "  Fields:", "every top-level field belongs to a group")
	assert.Contains(t, rootHelp, "    databricks air run -h config.compute.accelerator_type\n", "the example must be a runnable command")
	// The agent skill pointer follows the fields, so it doesn't push them down.
	assert.Greater(t, strings.Index(rootHelp, "databricks-ai-runtime skill"), strings.Index(rootHelp, "usage_policy_id"))
	assert.Contains(t, rootHelp, "databricks aitools install --skills-only --skills databricks-ai-runtime")

	// Pool fields are set apart from the fields every run needs.
	var compute strings.Builder
	require.NoError(t, writeConfigFieldHelp(&compute, "config.compute"))
	fields, capacity, found := strings.Cut(compute.String(), "  GPU Pools (optional):\n")
	require.True(t, found)
	assert.Contains(t, fields, "  Fields:\n    num_accelerators     (required) ")
	assert.Contains(t, fields, "    accelerator_type     (required) ")
	assert.NotContains(t, fields, "pool_id")
	assert.NotContains(t, capacity, "    pool_id ")
	assert.Contains(t, capacity, "    accelerator_pool_id ")
	assert.Contains(t, capacity, "    priority_class ")

	require.Error(t, writeConfigFieldHelp(&strings.Builder{}, "config.nope"))
}

func TestRunCommandHelpComputeOptions(t *testing.T) {
	// An empty wantOptions means the help must omit the list entirely.
	tests := []struct {
		name        string
		statusCode  int
		response    string
		wantOptions string
		wantWarning bool
	}{
		{
			name:        "workspace subset",
			response:    `{"compute_options":[{"hardware_accelerator":"GPU_8xH100","per_node_accelerator_count":4,"launch_stage":"PUBLIC_PREVIEW"},{"hardware_accelerator":"GPU_FUTURE","per_node_accelerator_count":16},{"hardware_accelerator":"GPU_1xA10"}]}`,
			wantOptions: "    GPU_8xH100 - 4 accelerators per node [Public Preview]\n    GPU_FUTURE - 16 accelerators per node\n    GPU_1xA10 - 1 accelerator per node",
		},
		{
			name:        "workspace confirms RTX6000 availability",
			response:    `{"compute_options":[{"hardware_accelerator":"GPU_1xRTX6000","per_node_accelerator_count":1,"launch_stage":"GA"}]}`,
			wantOptions: "    GPU_1xRTX6000 - 1 accelerator per node",
		},
		{
			name:        "empty response",
			response:    `{}`,
			wantOptions: "    No accelerator types are supported for AI Runtime in this workspace.",
		},
		{
			name:        "endpoint unavailable warns and omits the list",
			statusCode:  http.StatusNotFound,
			response:    `{"error_code":"NOT_FOUND","message":"ListComputeOptions is not yet enabled."}`,
			wantWarning: true,
		},
		{
			name:        "unexpected API error warns and omits the list",
			statusCode:  http.StatusInternalServerError,
			response:    `{"error_code":"INTERNAL_ERROR","message":"Internal error."}`,
			wantWarning: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.statusCode != 0 {
					w.WriteHeader(tt.statusCode)
				}
				_, _ = w.Write([]byte(tt.response))
			}))
			t.Cleanup(srv.Close)

			var out, errOut strings.Builder
			cmd := newRunCommand(true)
			cmd.SetContext(cmdctx.SetWorkspaceClient(t.Context(), newTestWorkspaceClient(t, srv.URL)))
			cmd.SetOut(&out)
			cmd.SetErr(&errOut)
			cmd.SetArgs([]string{"-h", "config.compute"})
			require.NoError(t, cmd.Execute())

			if tt.wantOptions == "" {
				assert.NotContains(t, out.String(), "Supported accelerator types")
			} else {
				options, found := strings.CutPrefix(out.String(), "config.compute\n  Which accelerators to run on and how many.\n\n  Supported accelerator types in this workspace:\n")
				require.True(t, found)
				options, _, found = strings.Cut(options, "\n\n  Fields:")
				require.True(t, found)
				assert.Equal(t, tt.wantOptions, options)
			}
			if tt.wantWarning {
				assert.Equal(t, "Warning: couldn't fetch the accelerator types available in this workspace.\n", errOut.String())
			} else {
				assert.Empty(t, errOut.String())
			}
		})
	}
}

func TestFormatSupportedAcceleratorCounts(t *testing.T) {
	tests := []struct {
		name     string
		option   computeOption
		want     string
		wantDocs bool
	}{
		{"single GPU", computeOption{PerNodeAcceleratorCount: new(1), MultiNodeSupported: new(false)}, "1", false},
		{"single node with eight GPUs", computeOption{PerNodeAcceleratorCount: new(8), MultiNodeSupported: new(false)}, "8", false},
		{"multiple nodes", computeOption{PerNodeAcceleratorCount: new(8), MultiNodeSupported: new(true)}, "multiples of 8 (8, 16, 24, ...)", false},
		{"workspace exception", computeOption{HardwareAccelerator: "GPU_1xH100", PerNodeAcceleratorCount: new(1), MultiNodeSupported: new(true)}, "positive integers (1, 2, 3, ...)", false},
		{"server count overrides type name", computeOption{HardwareAccelerator: "GPU_8xH100", PerNodeAcceleratorCount: new(4), MultiNodeSupported: new(true)}, "multiples of 4 (4, 8, 12, ...)", false},
		{"missing count", computeOption{HardwareAccelerator: "GPU_1xH100", MultiNodeSupported: new(false)}, "see Docs below", true},
		{"missing multi-node support", computeOption{PerNodeAcceleratorCount: new(1)}, "see Docs below", true},
		{"zero count", computeOption{PerNodeAcceleratorCount: new(0), MultiNodeSupported: new(true)}, "see Docs below", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, needsDocs := formatSupportedAcceleratorCounts(tt.option)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantDocs, needsDocs)
		})
	}
}

func TestRenderComputeHelpDocs(t *testing.T) {
	complete := computeOption{HardwareAccelerator: "GPU_8xH100", PerNodeAcceleratorCount: new(8), MultiNodeSupported: new(true)}
	partial := computeOption{HardwareAccelerator: "GPU_1xH100", PerNodeAcceleratorCount: new(1)}
	tests := []struct {
		name     string
		path     string
		options  []computeOption
		wantDocs bool
	}{
		{"complete counts", "config.compute.num_accelerators", []computeOption{complete}, false},
		{"partial counts", "config.compute.num_accelerators", []computeOption{complete, partial}, true},
		{"unavailable counts", "config.compute.num_accelerators", nil, true},
		{"empty counts", "config.compute.num_accelerators", []computeOption{}, true},
		{"available types", "config.compute.accelerator_type", []computeOption{complete, partial}, false},
		{"unavailable types", "config.compute.accelerator_type", nil, true},
		{"empty types", "config.compute.accelerator_type", []computeOption{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field, err := resolveConfigField(tt.path)
			require.NoError(t, err)
			var out strings.Builder
			renderConfigField(&out, runCommandPath, field, tt.options, false)
			if tt.wantDocs {
				assert.Contains(t, out.String(), "\n  Docs:\n")
				assert.Contains(t, out.String(), "#accelerator-types")
			} else {
				assert.NotContains(t, out.String(), "\n  Docs:\n")
			}
		})
	}
}

func TestRunCommandHelpComputeOptionsUsesBundleTarget(t *testing.T) {
	testutil.CleanupEnvironment(t)

	var defaultHit, targetHit bool
	defaultServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == computeOptionsPath {
			defaultHit = true
			_, _ = w.Write([]byte(`{"compute_options":[{"hardware_accelerator":"GPU_DEFAULT","per_node_accelerator_count":1}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(defaultServer.Close)
	targetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == computeOptionsPath {
			targetHit = true
			_, _ = w.Write([]byte(`{"compute_options":[{"hardware_accelerator":"GPU_TARGET","per_node_accelerator_count":1}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(targetServer.Close)

	dir := t.TempDir()
	t.Chdir(dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".databrickscfg"), []byte(fmt.Sprintf(`
[DEFAULT]
host = %s
token = token

[TARGET]
host = %s
token = token
`, defaultServer.URL, targetServer.URL)), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(dir, ".databrickscfg"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(`
bundle:
  name: compute-help-test
targets:
  other:
    default: true
    workspace:
      profile: DEFAULT
  selected:
    workspace:
      profile: TARGET
`), 0o600))

	var out strings.Builder
	cmd := newRunCommand(true)
	cmd.PersistentFlags().String("target", "", "bundle target")
	cmd.SetContext(t.Context())
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--target", "selected", "-h", "config.compute"})
	require.NoError(t, cmd.Execute())

	assert.True(t, targetHit)
	assert.False(t, defaultHit)
	assert.Contains(t, out.String(), "GPU_TARGET - 1 accelerator per node")
	assert.NotContains(t, out.String(), "GPU_DEFAULT")
}

// Guards against adding a schema field without a help: tag.
func TestConfigFieldsAllDocumented(t *testing.T) {
	root, err := resolveConfigField("config")
	require.NoError(t, err)

	var walk func(fields []configField)
	walk = func(fields []configField) {
		for _, f := range fields {
			if f.hidden {
				continue
			}
			assert.NotEmpty(t, f.help, "%s is missing a help: struct tag", f.path)
			assert.NotEmpty(t, f.typeName, "%s has no type name", f.path)
			walk(f.children)
		}
	}
	walk(root.children)
}

func TestFirstSentence(t *testing.T) {
	tests := []struct{ in, want string }{
		{"One sentence with no period", "One sentence with no period"},
		{"First. Second.", "First."},
		{"Which accelerator, e.g. GPU_1xA10. See the docs.", "Which accelerator, e.g. GPU_1xA10."},
		{"Use numpy, torch, etc. Then run.", "Use numpy, torch, etc. Then run."},
		{"Prod i.e. production. Details.", "Prod i.e. production."},
		{"Ends with abbreviation etc.", "Ends with abbreviation etc."},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, firstSentence(tt.in))
	}
}

func TestRunCommandHelpUnifiedHostLoginHint(t *testing.T) {
	testutil.CleanupEnvironment(t)
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(dir, ".databrickscfg"))
	t.Setenv("DATABRICKS_AUTH_TYPE", "databricks-cli")
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/databricks-config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"account_id":"test-account","workspace_id":"12345","oidc_endpoint":"http://%s/oidc/accounts/test-account"}`, r.Host)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_HOST", server.URL)

	var out, errOut strings.Builder
	cmd := newRunCommand(true)
	cmd.SetContext(t.Context())
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"-h", "config.compute.accelerator_type"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, out.String(), "config.compute.accelerator_type")
	assert.Contains(t, errOut.String(), "databricks auth login --host "+server.URL+" --account-id test-account")
}

func TestRunCommandHelpOAuthDiscoveryError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/databricks-config", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, "{}")
	})
	mux.HandleFunc("GET /oidc/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintln(w, "<!DOCTYPE HTML>")
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	testutil.CleanupEnvironment(t)
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "expired-workspace")
	configFile := filepath.Join(home, ".databrickscfg")
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	require.NoError(t, os.WriteFile(configFile,
		[]byte("[expired-workspace]\nhost = "+server.URL+"\nauth_type = databricks-cli\n"), 0o600))
	tokenDir := filepath.Join(home, ".databricks")
	require.NoError(t, os.MkdirAll(tokenDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(tokenDir, "token-cache.json"),
		[]byte(`{"version":1,"tokens":{"expired-workspace":{"access_token":"test","token_type":"Bearer","refresh_token":"test","expiry":"2020-01-01T00:00:00Z"}}}`), 0o600))

	var out, errOut strings.Builder
	cmd := newRunCommand(true)
	cmd.SetContext(t.Context())
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"-h", "config.compute.accelerator_type"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, out.String(), "config.compute.accelerator_type")
	assert.NotContains(t, out.String(), "Warning:")
	assert.Contains(t, errOut.String(), "fetching OAuth endpoints: failed to get OAuth endpoints: http 404")
	assert.NotContains(t, errOut.String(), "Config:")
}

// Plain -h must fall back to command help. A detached command has no parent to
// inherit a help function from, so this also covers that nil case.
func TestRunCommandHelp_NoConfigPath(t *testing.T) {
	var out strings.Builder
	cmd := newRunCommand(true)
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-h"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, out.String(), "Usage:")
	assert.NotContains(t, out.String(), "Fields:")
}

// -h with a config path documents the field instead of the command, and does so
// without the otherwise-required --file.
func TestRunCommandHelp_ConfigPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"compute_options":[{"hardware_accelerator":"GPU_FUTURE","per_node_accelerator_count":16}]}`))
	}))
	t.Cleanup(srv.Close)

	var out strings.Builder
	cmd := newRunCommand(true)
	cmd.SetContext(cmdctx.SetWorkspaceClient(t.Context(), newTestWorkspaceClient(t, srv.URL)))
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-h", "config.compute.accelerator_type"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, out.String(), "config.compute.accelerator_type")
	assert.Contains(t, out.String(), "GPU_FUTURE - 16 accelerators per node")
	assert.Contains(t, out.String(), "Type:     string")
	assert.NotContains(t, out.String(), "Usage:")
}

// An unresolvable path reports to stderr and still exits cleanly, matching how
// cobra treats the help path.
func TestRunCommandHelp_UnknownConfigPath(t *testing.T) {
	var out, errOut strings.Builder
	cmd := newRunCommand(true)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"-h", "config.nope"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, errOut.String(), `unknown config field "config.nope"`)
	assert.Empty(t, out.String())
}

// Both `-h config.<field>` and --override path validation must resolve against
// the one configSchema() walk, so a field valid for one is valid for the other.
// This guards against the two features drifting apart again.
func TestConfigSchemaSharedByHelpAndOverride(t *testing.T) {
	paths := []string{
		"compute.num_accelerators",
		"environment.unity_catalog_image",
		"code_source.root_path",
		"env_variables.MY_VAR", // free-form sub-path
	}

	for _, p := range []string{"code_source.type", "code_source.snapshot.root_path"} {
		t.Run(p+" compatibility override", func(t *testing.T) {
			require.NoError(t, validateOverridePaths([]overrideEntry{{path: p, raw: "x"}}, configSchema()))
			_, err := resolveConfigField(p)
			require.Error(t, err)
		})
	}
	for _, p := range paths {
		t.Run(p, func(t *testing.T) {
			require.NoError(t, validateOverridePaths([]overrideEntry{{path: p, raw: "x"}}, configSchema()))
			// The help path accepts the same field (free-form sub-paths resolve to
			// the map itself, which is the schema's most specific node).
			_, err := resolveConfigField(p)
			if !strings.Contains(p, "env_variables") {
				require.NoError(t, err)
			}
		})
	}

	// A field unknown to one is unknown to the other.
	require.Error(t, validateOverridePaths([]overrideEntry{{path: "compute.bogus", raw: "x"}}, configSchema()))
	_, err := resolveConfigField("compute.bogus")
	require.Error(t, err)
}

func TestRequiredMarker(t *testing.T) {
	tests := []struct {
		required string
		want     string
	}{
		{"yes", "(required)"},
		{"when code_source is set", "(required when code_source is set)"},
		{"unless containers is set", "(required unless containers is set)"},
		// A choice between siblings is explained in the field's own help.
		{"one of branch or commit", ""},
		{"", ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, requiredMarker(configField{required: tt.required}), tt.required)
	}
}

func TestGroupFieldsRequiredFirst(t *testing.T) {
	fields := []configField{
		{path: "config.a", group: "G"},
		{path: "config.b", group: "G", required: "yes"},
		{path: "config.c", group: "Other", required: "yes"},
		{path: "config.d", group: "G", required: "unless a is set"},
		{path: "config.e", group: "G", hidden: true, required: "yes"},
		{path: "config.f", group: "G"},
	}
	var got []string
	for _, f := range groupFieldsRequiredFirst(fields, "G") {
		got = append(got, configLeafName(f.path))
	}
	assert.Equal(t, []string{"b", "d", "a", "f"}, got)
}

func TestConfigFieldHelpListsDocsForEveryCloud(t *testing.T) {
	for _, tt := range []struct {
		path string
		docs string
	}{
		{
			path: "config.environment.version",
			docs: "  Docs:\n" +
				"    AWS:   https://docs.databricks.com/aws/en/machine-learning/ai-runtime/develop-workloads/environment.md\n" +
				"    Azure: https://learn.microsoft.com/azure/databricks/machine-learning/ai-runtime/develop-workloads/environment?accept=text/markdown\n",
		},
		{
			path: "config.environment.dependencies",
			docs: "  Docs:\n" +
				"    AWS:   https://docs.databricks.com/aws/en/machine-learning/ai-runtime/connecting/cli/yaml-config.md#environment\n" +
				"    Azure: https://learn.microsoft.com/azure/databricks/machine-learning/ai-runtime/connecting/cli/yaml-config?accept=text/markdown#environment\n",
		},
	} {
		t.Run(tt.path, func(t *testing.T) {
			var out strings.Builder
			require.NoError(t, writeConfigFieldHelp(&out, tt.path))
			help := out.String()
			assert.Contains(t, help, tt.docs)
			assert.Less(t, strings.Index(help, "  Docs:"), strings.Index(help, "  Type:"))
		})
	}

	// Inline links would only cover one cloud, so docs links live in the Docs section.
	for _, f := range configSchema().children {
		assertNoInlineDocsLinks(t, f)
	}
}

func TestEnvironmentVersionHelpLinksPackagePins(t *testing.T) {
	var out strings.Builder
	require.NoError(t, writeConfigFieldHelp(&out, "config.environment.version"))
	// The links hardcode the default version, so they must track it.
	version := strings.TrimPrefix(defaultDlRuntimeImage, "CLIENT-GPU-")
	for _, kind := range []string{"ai", "env"} {
		assert.Contains(t, out.String(), "https://docs.databricks.com/aws/en/documents/requirements-"+kind+"-gpu-"+version+".txt")
	}
}

func assertNoInlineDocsLinks(t *testing.T, f configField) {
	t.Helper()
	// environment.version links the preinstalled-package lists, which exist only on the AWS docs site, so its help is exempt.
	if f.path != "config.environment.version" {
		assert.NotContains(t, f.help, "docs.databricks.com", "%s: use the docs tag instead of an inline link", f.path)
	}
	for _, c := range f.children {
		assertNoInlineDocsLinks(t, c)
	}
}

func TestLoadRunConfigAcceleratorPool(t *testing.T) {
	for _, tc := range []struct {
		name, fields, wantErr string
	}{
		{name: "explicit", fields: "  accelerator_pool_id: pool-1\n"},
		{name: "legacy rejected", fields: "  pool_id: pool-1\n", wantErr: `unknown field "compute.pool_id"; did you mean "accelerator_pool_id"?`},
		{name: "alias rejected alongside selector", fields: "  accelerator_pool_id: pool-1\n  pool_id: pool-1\n", wantErr: `unknown field "compute.pool_id"; did you mean "accelerator_pool_id"?`},
		{name: "conflicting", fields: "  accelerator_pool_id: pool-1\n  pool_id: pool-2\n", wantErr: `unknown field "compute.pool_id"; did you mean "accelerator_pool_id"?`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadRunConfig(writeConfig(t, minimalConfig+tc.fields))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, new("pool-1"), cfg.Compute.AcceleratorPoolID)
		})
	}
}

// The --override path re-decodes and re-validates the config, so the policy rules
// must hold there too and not just for fields set in the YAML file.
func TestOverrideUsagePolicyValidation(t *testing.T) {
	t.Run("override trips mutual exclusion", func(t *testing.T) {
		cfgPath := writeConfigFile(t, "run.yaml", minimalConfig+"usage_policy_id: 12345678-90ab-cdef-1234-567890abcdef\n")
		_, err := loadRunConfigWithOverrides(t.Context(), cfgPath, []string{"usage_policy_name=team-a"})
		require.ErrorContains(t, err, "mutually exclusive")
	})

	t.Run("override id is UUID-checked", func(t *testing.T) {
		cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
		_, err := loadRunConfigWithOverrides(t.Context(), cfgPath, []string{"usage_policy_id=team-a"})
		require.ErrorContains(t, err, "must be a UUID")
	})
}
