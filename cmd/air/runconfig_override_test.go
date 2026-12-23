package aircmd

import (
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseOverrides(t *testing.T) {
	tests := []struct {
		name    string
		in      []string
		want    []overrideEntry
		wantErr string
	}{
		{
			name: "key=value pairs preserve order",
			in:   []string{"compute.num_accelerators=8", "timeout_minutes=45"},
			want: []overrideEntry{
				{path: "compute.num_accelerators", raw: "8"},
				{path: "timeout_minutes", raw: "45"},
			},
		},
		{
			name: "value may contain =",
			in:   []string{"env_variables.EXPR=a=b"},
			want: []overrideEntry{{path: "env_variables.EXPR", raw: "a=b"}},
		},
		{
			name: "key is trimmed",
			in:   []string{"  timeout_minutes = 45"},
			want: []overrideEntry{{path: "timeout_minutes", raw: " 45"}},
		},
		{
			name:    "missing = is rejected",
			in:      []string{"compute.num_accelerators"},
			wantErr: `expected KEY=VALUE`,
		},
		{
			name:    "a .yaml token hints at -f",
			in:      []string{"train.yaml"},
			wantErr: `looks like a config file`,
		},
		{
			name:    "empty key is rejected",
			in:      []string{"=5"},
			wantErr: `empty key`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOverrides(tt.in)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestValidateOverridePaths(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr string
	}{
		{name: "known top-level field", path: "experiment_name"},
		{name: "known nested field", path: "compute.num_accelerators"},
		{name: "new unity catalog image field", path: "environment.unity_catalog_image"},
		{name: "env variables delivery field", path: "env_variables_delivery"},
		{name: "free-form sub-path", path: "env_variables.MY_VAR"},
		{name: "deep free-form sub-path", path: "parameters.model.layers"},
		{
			name:    "unknown top-level field",
			path:    "bogus",
			wantErr: `"bogus" is not a known field`,
		},
		{
			name:    "unknown nested field",
			path:    "compute.bogus",
			wantErr: `"bogus" is not a known field`,
		},
		{
			name:    "sub-field of a scalar",
			path:    "command.sub",
			wantErr: `"command" is not a nested object`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateOverridePaths([]overrideEntry{{path: tt.path, raw: "x"}}, configSchema())
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

// Only a shell command is kept as written; every other field is read as YAML.
func TestValidateOverridePathsMarksCommands(t *testing.T) {
	tests := []struct {
		schema configField
		path   string
		want   bool
	}{
		{configSchema(), "command", true},
		{configSchema(), "experiment_name", false},
		{configSchema(), "env_variables.CMD", false},
		{configSchema(), "compute.num_accelerators", false},
		{registerSchema(), "engine.command", true},
		{registerSchema(), "uc_model", false},
		{serveSchema(), "endpoint_name", false},
	}
	for _, tt := range tests {
		entries := []overrideEntry{{path: tt.path, raw: "x"}}
		require.NoError(t, validateOverridePaths(entries, tt.schema), tt.path)
		assert.Equal(t, tt.want, entries[0].shell, tt.path)
	}
}

// overrideBaseConfig is a valid 8-GPU config the override tests mutate.
const overrideBaseConfig = `experiment_name: smoke
command: python train.py
compute:
  accelerator_type: GPU_8xH100
  num_accelerators: 8
env_variables:
  EXISTING: hello
`

func TestLoadRunConfigWithOverrides(t *testing.T) {
	t.Run("no overrides matches loadRunConfig", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), nil)
		require.NoError(t, err)
		assert.Equal(t, 8, cfg.Compute.NumAccelerators)
	})

	t.Run("typed scalar override is coerced", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"compute.num_accelerators=16"})
		require.NoError(t, err)
		assert.Equal(t, 16, cfg.Compute.NumAccelerators)
	})

	t.Run("multiple overrides all apply", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"compute.num_accelerators=16", "timeout_minutes=45"})
		require.NoError(t, err)
		assert.Equal(t, 16, cfg.Compute.NumAccelerators)
		require.NotNil(t, cfg.TimeoutMinutes)
		assert.Equal(t, 45, *cfg.TimeoutMinutes)
	})

	t.Run("free-form env var adds a key as a string", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"env_variables.RANK=0"})
		require.NoError(t, err)
		// A numeric-looking value stays a string because env_variables is map[string]string.
		assert.Equal(t, "0", cfg.EnvVariables["RANK"])
	})

	for _, path := range []string{"code_source.root_path", "code_source.snapshot.root_path"} {
		t.Run(path+" override", func(t *testing.T) {
			cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{path + "=/Workspace/x"})
			require.NoError(t, err)
			require.NotNil(t, cfg.CodeSource)
			require.NotNil(t, cfg.CodeSource.Snapshot)
			assert.Equal(t, "/Workspace/x", cfg.CodeSource.Snapshot.RootPath)
		})
	}

	t.Run("unity catalog image override applies", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"environment.unity_catalog_image=main.air.training:prod"})
		require.NoError(t, err)
		require.NotNil(t, cfg.Environment)
		assert.Equal(t, "main.air.training:prod", cfg.Environment.UnityCatalogImage)
	})

	t.Run("an empty path is still a file that can't be read", func(t *testing.T) {
		_, err := loadRunConfigWithOverrides(t.Context(), "", []string{"experiment_name=smoke", "command=nvidia-smi"})
		require.ErrorIs(t, err, fs.ErrNotExist)
	})

	t.Run("a command keeps its value as written", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"command=python train.py --tag a: b # not a comment"})
		require.NoError(t, err)
		require.NotNil(t, cfg.Command)
		assert.Equal(t, "python train.py --tag a: b # not a comment", *cfg.Command)
	})

	t.Run("a field that is not a command is still read as YAML", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"compute.num_accelerators=16 # more", "experiment_name=smoke # nightly"})
		require.NoError(t, err)
		assert.Equal(t, 16, cfg.Compute.NumAccelerators)
		assert.Equal(t, "smoke", cfg.ExperimentName)
	})

	t.Run("env variables delivery override opts into jobs_api", func(t *testing.T) {
		cfg, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"env_variables_delivery=jobs_api"})
		require.NoError(t, err)
		assert.True(t, cfg.deliversEnvVariablesInline())
	})

	t.Run("env variables delivery override value is validated", func(t *testing.T) {
		_, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"env_variables_delivery=inline"})
		require.ErrorContains(t, err, "env_variables_delivery must be 'sidecar' or 'jobs_api'")
	})

	t.Run("unknown path errors before mutation", func(t *testing.T) {
		_, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"bogus=1"})
		require.ErrorContains(t, err, `"bogus" is not a known field`)
	})

	t.Run("semantic validation runs after override", func(t *testing.T) {
		// 3 is a known field with a valid type, so only validate() can reject it.
		_, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"compute.num_accelerators=3"})
		require.ErrorContains(t, err, "must be a multiple of 8")
	})

	t.Run("type mismatch is rejected on re-decode", func(t *testing.T) {
		_, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"compute.num_accelerators=abc"})
		require.Error(t, err)
	})

	t.Run("malformed override is rejected", func(t *testing.T) {
		_, err := loadRunConfigWithOverrides(t.Context(), writeConfig(t, overrideBaseConfig), []string{"compute.num_accelerators"})
		require.ErrorContains(t, err, "expected KEY=VALUE")
	})
}

// A malformed --override is a usage error for run, ssh and every model command that reads one.
func TestOverrideArgumentErrorsAreUsageErrors(t *testing.T) {
	tests := []struct {
		name      string
		overrides []string
	}{
		{name: "no equals sign", overrides: []string{"compute.num_accelerators"}},
		{name: "empty key", overrides: []string{"=8"}},
		{name: "unknown field", overrides: []string{"bogus=1"}},
		{name: "sub-field of a scalar", overrides: []string{"compute.num_accelerators.x=1"}},
		{name: "value that is not YAML", overrides: []string{"timeout_minutes=[1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, overrideBaseConfig)
			_, err := loadRunConfigWithOverrides(t.Context(), path, tt.overrides)
			require.Error(t, err)
			assert.Equal(t, exitcode.Usage, root.ExitStatus(err))

			_, err = loadSSHRunConfig(t.Context(), path, tt.overrides)
			require.Error(t, err)
			assert.Equal(t, exitcode.Usage, root.ExitStatus(err))
		})
	}
}

// A config file that can't be read is a file system error, not a bad --override.
func TestOverrideMissingFileIsFileSystemError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yml")
	_, err := loadRunConfigWithOverrides(t.Context(), path, []string{"compute.num_accelerators=8"})
	require.Error(t, err)
	assert.Equal(t, exitcode.FileSystem, root.ExitStatus(err))
}
