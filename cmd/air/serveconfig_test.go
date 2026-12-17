package aircmd

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minimalServeConfig serves the newest READY version on the compute the endpoint
// has, or the default compute if the endpoint is new.
const minimalServeConfig = `uc_model: main.models.qwen
endpoint_name: qwen-chat
`

// gpuServeConfig serves version 3 on replicas.
const gpuServeConfig = minimalServeConfig + `model_version: 3
compute:
  gpu:
    accelerator_type: GPU_1xA10
    min_replicas: 1
    max_replicas: 2
`

// dedicatedServeConfig serves a dedicated checkpoint on dedicated compute.
const dedicatedServeConfig = minimalServeConfig + `compute:
  mode: throughput_optimized
  model_units:
    min_units: 900
    max_units: 900
`

// commandServeConfig starts the model server with a command of its own.
const commandServeConfig = minimalServeConfig + `engine:
  command: python serve.py --context 4096
`

// Versions as their MLmodel describes them.
var (
	commandPackage   = versionPackage{command: true, task: "llm/v1/chat"}
	dedicatedPackage = versionPackage{dedicated: true}
	otherPackage     = versionPackage{}
)

func loadServeConfigText(t *testing.T, text string, overrides ...string) (*serveConfig, error) {
	t.Helper()
	return loadServeConfig(t.Context(), serveOptions{file: writeConfigFile(t, "serve.yaml", text), overrides: overrides})
}

func TestServeConfigDefaultsFollowThePackage(t *testing.T) {
	cfg, err := loadServeConfigText(t, minimalServeConfig)
	require.NoError(t, err)
	tests := []struct {
		name string
		pkg  versionPackage
		want servedEntity
	}{
		{
			name: "a command",
			pkg:  commandPackage,
			want: servedEntity{EntityName: "main.models.qwen", EntityVersion: "3", Serving: servingCompute{WorkloadType: "GPU_MEDIUM", MinConcurrency: 4, MaxConcurrency: 4}, KeepCompute: true, FixedReplicas: true},
		},
		{
			name: "a dedicated checkpoint",
			pkg:  dedicatedPackage,
			want: servedEntity{EntityName: "main.models.qwen", EntityVersion: "3", Dedicated: &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY", ProvisionedModelUnits: 600}, KeepCompute: true},
		},
		{
			name: "any other version",
			pkg:  otherPackage,
			want: servedEntity{EntityName: "main.models.qwen", EntityVersion: "3", Serving: servingCompute{WorkloadType: "CPU", MinConcurrency: 4, MaxConcurrency: 4}, KeepCompute: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entity, err := cfg.servedEntity("3", tt.pkg)
			require.NoError(t, err)
			assert.Equal(t, tt.want, entity)
		})
	}

	// A config that names compute replaces the endpoint's, defaults included. An
	// override counts as naming it; a compute block with nothing in it doesn't.
	tests2 := []struct {
		name      string
		config    string
		overrides []string
		want      bool
	}{
		{
			name:   "a gpu block",
			config: gpuServeConfig,
		},
		{
			name:      "an override under compute",
			config:    minimalServeConfig,
			overrides: []string{"compute.gpu.max_replicas=2"},
		},
		{
			name:   "an empty compute block",
			config: minimalServeConfig + "compute: {}\n",
			want:   true,
		},
		{
			name:   "a compute key with no value",
			config: minimalServeConfig + "compute:\n",
			want:   true,
		},
	}
	for _, tt := range tests2 {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadServeConfigText(t, tt.config, tt.overrides...)
			require.NoError(t, err)
			// A version that isn't served by its command takes the range in gpuServeConfig.
			entity, err := cfg.servedEntity("3", otherPackage)
			require.NoError(t, err)
			assert.Equal(t, tt.want, entity.KeepCompute)
		})
	}
}

func TestServeConfigGPU(t *testing.T) {
	cfg, err := loadServeConfigText(t, gpuServeConfig)
	require.NoError(t, err)
	assert.Equal(t, "3", *cfg.ModelVersion)
	entity, err := cfg.servedEntity("3", otherPackage)
	require.NoError(t, err)
	assert.Equal(t, servingCompute{WorkloadType: "GPU_MEDIUM", MinConcurrency: 4, MaxConcurrency: 8}, entity.Serving)
	assert.Nil(t, entity.Dedicated)
}

func TestServeConfigDedicated(t *testing.T) {
	cfg, err := loadServeConfigText(t, dedicatedServeConfig)
	require.NoError(t, err)
	entity, err := cfg.servedEntity("3", dedicatedPackage)
	require.NoError(t, err)
	assert.Equal(t, &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_THROUGHPUT", ProvisionedModelUnits: 900}, entity.Dedicated)
}

func TestServeConfigPartialBlocksTakeDefaults(t *testing.T) {
	tests := []struct {
		name string
		text string
		pkg  versionPackage
		want servedEntity
	}{
		{
			name: "only a mode",
			text: minimalServeConfig + "compute: {mode: Throughput_Optimized}\n",
			pkg:  dedicatedPackage,
			want: servedEntity{Dedicated: &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_THROUGHPUT", ProvisionedModelUnits: 600}},
		},
		{
			name: "only min_units",
			text: minimalServeConfig + "compute: {model_units: {min_units: 50}}\n",
			pkg:  dedicatedPackage,
			want: servedEntity{Dedicated: &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY", ProvisionedModelUnits: 50}},
		},
		{
			name: "only max_units",
			text: minimalServeConfig + "compute: {model_units: {max_units: 100}}\n",
			pkg:  dedicatedPackage,
			want: servedEntity{Dedicated: &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY", ProvisionedModelUnits: 100}},
		},
		{
			name: "only an accelerator",
			text: minimalServeConfig + "compute: {gpu: {accelerator_type: GPU_1xH100}}\n",
			pkg:  commandPackage,
			want: servedEntity{Serving: servingCompute{WorkloadType: "GPU_XLARGE", MinConcurrency: 4, MaxConcurrency: 4}},
		},
		{
			name: "only min_replicas",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: 2}}\n",
			pkg:  commandPackage,
			want: servedEntity{Serving: servingCompute{WorkloadType: "GPU_MEDIUM", MinConcurrency: 8, MaxConcurrency: 8}},
		},
		{
			name: "scale to zero",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: 0}}\n",
			pkg:  otherPackage,
			want: servedEntity{Serving: servingCompute{WorkloadType: "CPU", MinConcurrency: 0, MaxConcurrency: 4, ScaleToZero: true}},
		},
		{
			name: "only max_replicas",
			text: minimalServeConfig + "compute: {gpu: {max_replicas: 5}}\n",
			pkg:  otherPackage,
			want: servedEntity{Serving: servingCompute{WorkloadType: "CPU", MinConcurrency: 4, MaxConcurrency: 20}},
		},
		{
			name: "a command that scales to zero",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: 0, max_replicas: 2}}\n",
			pkg:  commandPackage,
			want: servedEntity{Serving: servingCompute{WorkloadType: "GPU_MEDIUM", MinConcurrency: 0, MaxConcurrency: 8, ScaleToZero: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadServeConfigText(t, tt.text)
			require.NoError(t, err)
			entity, err := cfg.servedEntity("3", tt.pkg)
			require.NoError(t, err)
			tt.want.EntityName, tt.want.EntityVersion = "main.models.qwen", "3"
			// A version served by its command runs on a fixed number of replicas.
			tt.want.FixedReplicas = tt.pkg.command
			assert.Equal(t, tt.want, entity)
		})
	}
}

func TestServeConfigAcceleratorTable(t *testing.T) {
	for accelerator, workload := range map[string]string{
		"GPU_1xA10":     "GPU_MEDIUM",
		"GPU_4xA10":     "MULTIGPU_MEDIUM",
		"GPU_8xA10":     "GPU_MEDIUM_8",
		"GPU_1xH100":    "GPU_XLARGE",
		"GPU_8xH100":    "GPU_XLARGE_8",
		"GPU_1xRTX6000": "GPU_LARGE_RTX",
		"CPU":           "CPU",
	} {
		cfg, err := loadServeConfigText(t, minimalServeConfig+"compute: {gpu: {accelerator_type: "+accelerator+"}}\n")
		require.NoError(t, err, accelerator)
		entity, err := cfg.servedEntity("3", otherPackage)
		require.NoError(t, err, accelerator)
		assert.Equal(t, workload, entity.Serving.WorkloadType, accelerator)
	}
}

func TestServeConfigRefusesComputeOfTheOtherKind(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		pkg     versionPackage
		wantErr string
	}{
		{
			name:    "replicas for a dedicated checkpoint",
			text:    gpuServeConfig,
			pkg:     dedicatedPackage,
			wantErr: "compute.gpu can't be set: version 3 of main.models.qwen is a checkpoint registered without engine, which is served with dedicated inference; set compute.model_units, or leave compute out",
		},
		{
			name:    "model units for a command",
			text:    dedicatedServeConfig,
			pkg:     commandPackage,
			wantErr: "compute.model_units can't be set: it's for a checkpoint registered without engine, and version 3 of main.models.qwen isn't one; set compute.gpu, or leave compute out",
		},
		{
			name:    "model units for another version",
			text:    dedicatedServeConfig,
			pkg:     otherPackage,
			wantErr: "compute.model_units can't be set",
		},
		{
			name:    "a mode for a command",
			text:    minimalServeConfig + "compute: {mode: throughput_optimized}\n",
			pkg:     commandPackage,
			wantErr: "compute.mode can't be set: version 3 of main.models.qwen is served on replicas, which have no mode yet; leave it out",
		},
		{
			name:    "a mode for another version",
			text:    minimalServeConfig + "compute: {mode: latency_sensitive}\n",
			pkg:     otherPackage,
			wantErr: "compute.mode can't be set",
		},
		{
			name:    "CPU for a command",
			text:    minimalServeConfig + "compute: {gpu: {accelerator_type: CPU}}\n",
			pkg:     commandPackage,
			wantErr: "compute.gpu.accelerator_type can't be CPU: version 3 of main.models.qwen is served by its command, whose environment is registered for a GPU",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadServeConfigText(t, tt.text)
			require.NoError(t, err)
			_, err = cfg.servedEntity("3", tt.pkg)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestServeConfigRefusesAReplicaRangeForACommand(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		wantErr string
	}{
		{
			name:    "a range",
			text:    gpuServeConfig,
			wantErr: "compute.gpu.min_replicas must equal max_replicas, got 1 and 2: version 3 of main.models.qwen is served by its command, which Model Serving runs on a fixed number of replicas. Set both to the count you want, or min_replicas to 0 where your workspace lets such an endpoint scale to zero",
		},
		{
			// min_replicas defaults to 1, which the error says: the file never set it.
			name:    "only max_replicas",
			text:    minimalServeConfig + "compute: {gpu: {max_replicas: 5}}\n",
			wantErr: "compute.gpu.min_replicas must equal max_replicas, got 1 (its default) and 5: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadServeConfigText(t, tt.text)
			require.NoError(t, err)
			_, err = cfg.servedEntity("3", commandPackage)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestServeConfigValidation(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		wantErr string
	}{
		{
			name:    "no model name",
			text:    "endpoint_name: qwen-chat\n",
			wantErr: `uc_model must be a Unity Catalog model name as <catalog>.<schema>.<model>, got ""`,
		},
		{
			name:    "bad model name",
			text:    "uc_model: qwen\nendpoint_name: qwen-chat\n",
			wantErr: "uc_model must be a Unity Catalog model name",
		},
		{
			name:    "no endpoint",
			text:    "uc_model: main.models.qwen\n",
			wantErr: "endpoint_name is required: set the serving endpoint to serve on",
		},
		{
			name:    "endpoint with a path",
			text:    "uc_model: main.models.qwen\nendpoint_name: x/../../jobs\n",
			wantErr: `the endpoint name "x/../../jobs" has a character other than a-z, A-Z, 0-9, '-' or '_': set --endpoint-name or endpoint_name to another name`,
		},
		{
			name:    "a version that isn't a number",
			text:    minimalServeConfig + "model_version: v3\n",
			wantErr: `model_version must be a model version number such as 3, got "v3"`,
		},
		{
			name:    "version zero",
			text:    minimalServeConfig + "model_version: 0\n",
			wantErr: "model_version must be a model version number",
		},
		{
			name:    "an unknown mode",
			text:    minimalServeConfig + "compute: {mode: realtime}\n",
			wantErr: `compute.mode must be one of latency_sensitive, throughput_optimized, got "realtime"`,
		},
		{
			name:    "both kinds of compute",
			text:    minimalServeConfig + "compute: {gpu: {min_replicas: 1}, model_units: {min_units: 1}}\n",
			wantErr: "compute can set gpu or model_units, not both",
		},
		{
			name:    "a mode with replicas",
			text:    minimalServeConfig + "compute: {mode: latency_sensitive, gpu: {min_replicas: 1}}\n",
			wantErr: "compute.mode can't be set with compute.gpu: it selects the profile of dedicated inference, and replicas have no mode yet",
		},
		{
			name:    "a minimum whose concurrency overflows",
			text:    minimalServeConfig + "compute: {gpu: {min_replicas: 4611686018427387904}}\n",
			wantErr: "compute.gpu.min_replicas must be at most 536870911, got 4611686018427387904",
		},
		{
			name:    "an unknown accelerator",
			text:    minimalServeConfig + "compute: {gpu: {accelerator_type: GPU_2xA10}}\n",
			wantErr: `compute.gpu.accelerator_type must be one of GPU_1xA10, GPU_4xA10, GPU_8xA10, GPU_1xH100, GPU_8xH100, GPU_1xRTX6000, CPU, got "GPU_2xA10"`,
		},
		{
			name:    "a lowercase accelerator",
			text:    minimalServeConfig + "compute: {gpu: {accelerator_type: gpu_1xa10}}\n",
			wantErr: "compute.gpu.accelerator_type must be one of",
		},
		{
			name:    "a negative minimum",
			text:    minimalServeConfig + "compute: {gpu: {min_replicas: -1}}\n",
			wantErr: "compute.gpu.min_replicas must be 0 or more, got -1",
		},
		{
			name:    "a zero maximum",
			text:    minimalServeConfig + "compute: {gpu: {min_replicas: 0, max_replicas: 0}}\n",
			wantErr: "compute.gpu.max_replicas must be at least 1, got 0",
		},
		{
			name:    "a minimum above the maximum",
			text:    minimalServeConfig + "compute: {gpu: {min_replicas: 3, max_replicas: 2}}\n",
			wantErr: "compute.gpu.min_replicas must be at most max_replicas, got 3 and 2",
		},
		{
			name:    "a maximum whose concurrency overflows",
			text:    minimalServeConfig + "compute: {gpu: {max_replicas: 4611686018427387904}}\n",
			wantErr: "compute.gpu.max_replicas must be at most 536870911, got 4611686018427387904",
		},
		{
			name:    "a range on an H100",
			text:    minimalServeConfig + "compute: {gpu: {accelerator_type: GPU_1xH100, min_replicas: 1, max_replicas: 2}}\n",
			wantErr: "compute.gpu.min_replicas must equal max_replicas on GPU_1xH100, because endpoints there don't scale; got 1 and 2. Set both to the count you want",
		},
		{
			name:    "scale to zero on an H100",
			text:    minimalServeConfig + "compute: {gpu: {accelerator_type: GPU_8xH100, min_replicas: 0}}\n",
			wantErr: "compute.gpu.min_replicas must equal max_replicas on GPU_8xH100",
		},
		{
			// min_replicas defaults to 1, which the error says: the file never set it.
			name:    "only max_replicas on an H100",
			text:    minimalServeConfig + "compute: {gpu: {accelerator_type: GPU_1xH100, max_replicas: 5}}\n",
			wantErr: "compute.gpu.min_replicas must equal max_replicas on GPU_1xH100, because endpoints there don't scale; got 1 (its default) and 5. Set both to the count you want",
		},
		{
			name:    "half a replica",
			text:    minimalServeConfig + "compute: {gpu: {min_replicas: 0.5}}\n",
			wantErr: `"0.5" is not a whole number`,
		},
		{
			name:    "a unit range",
			text:    minimalServeConfig + "compute: {model_units: {min_units: 600, max_units: 900}}\n",
			wantErr: "compute.model_units.min_units must equal max_units, because dedicated endpoints don't scale yet; got 600 and 900",
		},
		{
			name:    "zero units",
			text:    minimalServeConfig + "compute: {model_units: {min_units: 0}}\n",
			wantErr: "compute.model_units must be above 0, got 0",
		},
		{
			name:    "a reservation term",
			text:    minimalServeConfig + "compute: {model_units: {reservation_term: ONE_MONTH}}\n",
			wantErr: "compute.model_units.reservation_term isn't supported yet",
		},
		{
			name:    "fractional units",
			text:    minimalServeConfig + "compute: {model_units: {min_units: 600.7}}\n",
			wantErr: `"600.7" is not a whole number`,
		},
		{
			name:    "a register field",
			text:    minimalServeConfig + "model_source: /Volumes/a/b/c/w\n",
			wantErr: `line 3: unknown field "model_source"; run "databricks air serve -h config" for the list of fields`,
		},
		{
			name:    "environment variables",
			text:    minimalServeConfig + "env_variables: {LOG_LEVEL: info}\n",
			wantErr: `line 3: unknown field "env_variables"; run "databricks air serve -h config" for the list of fields`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadServeConfigText(t, tt.text)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestServeConfigTabIndentation(t *testing.T) {
	const hint = "a tab can't indent YAML, use spaces"
	tests := []struct {
		name string
		text string
		// want is the end of the error, after "invalid config <path>: ".
		want string
	}{
		{
			name: "a tab that indents the line the parser stops on gets the hint",
			text: "uc_model: main.models.qwen\nendpoint_name: qwen-chat\ncompute:\n\tgpu:\n\t\taccelerator_type: GPU_1xA10\n",
			want: "yaml: line 4: found character that cannot start any token; " + hint,
		},
		{
			name: "a tab inside a quoted value on the line the parser stops on gets none",
			text: "uc_model: main.models.qwen\nendpoint_name: \"qwen\tchat\" x: y\n",
			want: "yaml: line 2: mapping values are not allowed in this context",
		},
		{
			name: "a tab in a flow collection, where it is legal, gets none",
			text: "uc_model: main.models.qwen\nmodel_version: [\n\t\"3\" 4]\n",
			want: "yaml: line 3: did not find expected ',' or ']'",
		},
		{
			name: "an error after the tab in a flow collection gets none",
			text: "uc_model: main.models.qwen\nmodel_version: [\n\t@x]\n",
			want: "yaml: line 3: found character that cannot start any token",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadServeConfigText(t, tt.text)
			require.Error(t, err)
			assert.True(t, strings.HasSuffix(err.Error(), ": "+tt.want), err.Error())
		})
	}

	t.Run("the hint is kept with an override", func(t *testing.T) {
		_, err := loadServeConfigText(t, "uc_model: main.models.qwen\nendpoint_name: qwen-chat\ncompute:\n\tgpu:\n\t\taccelerator_type: GPU_1xA10\n", "model_version=3")
		require.ErrorContains(t, err, "yaml: line 4: found character that cannot start any token; "+hint)
	})
}

func TestServeConfigSuggestsByParts(t *testing.T) {
	_, err := loadServeConfigText(t, "uc_model: main.models.qwen\nendpoint: qwen-chat\n")
	require.ErrorContains(t, err, `line 2: unknown field "endpoint"; did you mean "endpoint_name"? Run "databricks air serve -h config" for the list of fields`)

	// model is a part of uc_model and of model_version, so it gets no suggestion.
	_, err = loadServeConfigText(t, "uc_model: main.models.qwen\nmodel: qwen-chat\n")
	require.ErrorContains(t, err, `line 2: unknown field "model"; run "databricks air serve -h config" for the list of fields`)
	assert.NotContains(t, err.Error(), "did you mean")
}

func TestLoadServeConfigFromFlags(t *testing.T) {
	cfg, err := loadServeConfig(t.Context(), serveOptions{ucModel: "main.models.qwen", endpoint: "qwen-chat", modelVersion: "4"})
	require.NoError(t, err)
	assert.Equal(t, "main.models.qwen", cfg.UCModel)
	assert.Equal(t, "qwen-chat", cfg.Endpoint)
	assert.Equal(t, "4", *cfg.ModelVersion)
	assert.Nil(t, cfg.Compute)

	cfg, err = loadServeConfig(t.Context(), serveOptions{file: writeConfigFile(t, "serve.yaml", gpuServeConfig), endpoint: "other", modelVersion: "5", flagsSet: map[string]bool{endpointNameFlag: true, modelVersionFlag: true}})
	require.NoError(t, err)
	assert.Equal(t, "other", cfg.Endpoint)
	assert.Equal(t, "5", *cfg.ModelVersion)
	assert.NotNil(t, cfg.Compute.GPU)
}

func TestLoadServeConfigNeedsAFileOrBothFlags(t *testing.T) {
	for _, opts := range []serveOptions{{}, {ucModel: "a.b.c"}, {endpoint: "ep"}} {
		_, err := loadServeConfig(t.Context(), opts)
		assert.ErrorContains(t, err, "set --file, or both --uc-model and --endpoint-name")
	}
}

// An agent can size a dedicated-inference endpoint without writing a file.
func TestLoadServeConfigFromOverridesWithoutAFile(t *testing.T) {
	units := []string{"compute.model_units.min_units=33", "compute.model_units.max_units=33"}
	cfg, err := loadServeConfig(t.Context(), serveOptions{ucModel: "a.b.c", endpoint: "ep", overrides: units})
	require.NoError(t, err)
	require.NotNil(t, cfg.Compute)
	require.NotNil(t, cfg.Compute.ModelUnits)
	assert.Equal(t, wholeNumber(33), *cfg.Compute.ModelUnits.MinUnits)
	assert.Equal(t, wholeNumber(33), *cfg.Compute.ModelUnits.MaxUnits)

	// The overrides can carry every field.
	cfg, err = loadServeConfig(t.Context(), serveOptions{overrides: []string{"uc_model=a.b.c", "endpoint_name=ep", "model_version=4"}})
	require.NoError(t, err)
	assert.Equal(t, "ep", cfg.Endpoint)
	assert.Equal(t, "4", *cfg.ModelVersion)

	// A flag wins over an override of the same field, as it does over a file.
	cfg, err = loadServeConfig(t.Context(), serveOptions{ucModel: "a.b.c", endpoint: "ep", overrides: []string{"endpoint_name=other"}})
	require.NoError(t, err)
	assert.Equal(t, "ep", cfg.Endpoint)

	// Without the model or the endpoint, the error still says how to give them.
	_, err = loadServeConfig(t.Context(), serveOptions{overrides: units})
	assert.EqualError(t, err, "set --file, or both --uc-model and --endpoint-name")
	// What is unknown or mistyped in the overrides is named, without a line number:
	// there is no file for a line to be in.
	_, err = loadServeConfig(t.Context(), serveOptions{ucModel: "a.b.c", endpoint: "ep", overrides: []string{"compute.workers=2"}})
	assert.ErrorContains(t, err, `"workers" is not a known field`)
	_, err = loadServeConfig(t.Context(), serveOptions{ucModel: "a.b.c", endpoint: "ep", overrides: []string{"compute.gpu.min_replicas=abc"}})
	require.ErrorContains(t, err, "invalid config from --override: ")
	assert.NotContains(t, err.Error(), "line ")
	// An empty value unsets a file's field. Without a file it is an empty variable.
	_, err = loadServeConfig(t.Context(), serveOptions{ucModel: "a.b.c", endpoint: "ep", overrides: []string{"model_version="}})
	assert.EqualError(t, err, `invalid --override "model_version": the value is empty, and without --file there is no field to unset`)
}

func TestLoadServeConfigChecksFlagsByName(t *testing.T) {
	tests := []struct {
		name    string
		opts    serveOptions
		wantErr string
	}{
		{
			name:    "an empty version",
			opts:    serveOptions{ucModel: "a.b.c", endpoint: "ep", flagsSet: map[string]bool{modelVersionFlag: true}},
			wantErr: "--model-version cannot be empty",
		},
		{
			name:    "an empty endpoint over a file",
			opts:    serveOptions{file: "unused.yaml", flagsSet: map[string]bool{endpointNameFlag: true}},
			wantErr: "--endpoint-name cannot be empty",
		},
		{
			name:    "a bad version",
			opts:    serveOptions{ucModel: "a.b.c", endpoint: "ep", modelVersion: "latest"},
			wantErr: `--model-version must be a model version number such as 3, got "latest"`,
		},
		{
			name:    "a bad model",
			opts:    serveOptions{ucModel: "qwen", endpoint: "ep"},
			wantErr: `--uc-model must be a Unity Catalog model name as <catalog>.<schema>.<model>, got "qwen"`,
		},
		{
			name:    "a bad endpoint",
			opts:    serveOptions{ucModel: "a.b.c", endpoint: "a/b"},
			wantErr: `the endpoint name "a/b" has a character other than a-z, A-Z, 0-9, '-' or '_': set --endpoint-name or endpoint_name to another name`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadServeConfig(t.Context(), tt.opts)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// A template that leaves model_version blank must not end up serving the newest version.
func TestLoadServeConfigRejectsAnEmptyModelVersion(t *testing.T) {
	const want = "model_version is empty: set it to a version number such as 3, pass --model-version, or remove it to serve the newest READY version"
	for _, line := range []string{"model_version:", "model_version: # the release", "model_version: ~", "model_version: null"} {
		t.Run(line, func(t *testing.T) {
			_, err := loadServeConfigText(t, minimalServeConfig+line+"\n")
			assert.EqualError(t, err, want)
		})
	}

	_, err := loadServeConfigText(t, gpuServeConfig, "model_version=")
	assert.EqualError(t, err, want)

	// --model-version names the version, so what the file leaves blank doesn't matter.
	file := writeConfigFile(t, "serve.yaml", minimalServeConfig+"model_version:\n")
	cfg, err := loadServeConfig(t.Context(), serveOptions{file: file, modelVersion: "7"})
	require.NoError(t, err)
	require.NotNil(t, cfg.ModelVersion)
	assert.Equal(t, "7", *cfg.ModelVersion)

	// So does an override that names one.
	cfg, err = loadServeConfigText(t, minimalServeConfig+"model_version:\n", "model_version=5")
	require.NoError(t, err)
	assert.Equal(t, "5", *cfg.ModelVersion)

	// A file without the field still means the newest READY version.
	cfg, err = loadServeConfigText(t, minimalServeConfig)
	require.NoError(t, err)
	assert.Nil(t, cfg.ModelVersion)

	// Another mistake in the file is reported first, as it is without the blank field.
	_, err = loadServeConfigText(t, "uc_model: qwen\nendpoint_name: qwen-chat\nmodel_version:\n")
	assert.ErrorContains(t, err, "uc_model must be")
}

func TestLoadServeConfigOverride(t *testing.T) {
	cfg, err := loadServeConfigText(t, gpuServeConfig, "compute.gpu.max_replicas=4")
	require.NoError(t, err)
	entity, err := cfg.servedEntity("3", otherPackage)
	require.NoError(t, err)
	assert.Equal(t, 16, entity.Serving.MaxConcurrency)

	_, err = loadServeConfigText(t, gpuServeConfig, "compute.workers=2")
	assert.ErrorContains(t, err, `"workers" is not a known field`)
}

func TestServeSchemaHelp(t *testing.T) {
	field, err := resolveSchemaField(serveSchema(), "compute.gpu.min_replicas")
	require.NoError(t, err)
	assert.Empty(t, field.required)

	field, err = resolveSchemaField(serveSchema(), "endpoint_name")
	require.NoError(t, err)
	assert.Equal(t, "yes", field.required)
}

// The examples in the schema help must load, so the help can't drift from the YAML.
func TestServeSchemaHelpExamplesLoad(t *testing.T) {
	for _, example := range helpExamples(t, serveSchema(), 4) {
		_, err := loadServeConfigText(t, example)
		assert.NoError(t, err, example)
	}
}

// A dry run's JSON plan prints the engine and compute blocks from the structs the
// YAML is read into, so a field that isn't given its YAML name would be printed
// under its Go name.
func TestServeComputeIsPrintedUnderItsYAMLNames(t *testing.T) {
	var check func(typ reflect.Type)
	check = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct {
			return
		}
		for field := range typ.Fields() {
			if !field.IsExported() {
				continue
			}
			yamlName, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			jsonName, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			assert.NotEmpty(t, yamlName, "%s.%s", typ.Name(), field.Name)
			assert.Equal(t, yamlName, jsonName, "%s.%s", typ.Name(), field.Name)
			check(field.Type)
		}
	}
	check(reflect.TypeFor[serveComputeConfig]())
	check(reflect.TypeFor[serveEngineConfig]())
}

func TestServeConfigCommand(t *testing.T) {
	cfg, err := loadServeConfigText(t, commandServeConfig)
	require.NoError(t, err)
	entity, err := cfg.servedEntity("3", commandPackage)
	require.NoError(t, err)
	assert.Equal(t, "python serve.py --context 4096", entity.Command)

	// Without engine, the command the version was registered with starts the server.
	cfg, err = loadServeConfigText(t, minimalServeConfig)
	require.NoError(t, err)
	entity, err = cfg.servedEntity("3", commandPackage)
	require.NoError(t, err)
	assert.Empty(t, entity.Command)

	// An override sets it without a file's engine block, kept as written: read as
	// YAML, ": " would make this command a mapping.
	cfg, err = loadServeConfigText(t, minimalServeConfig, "engine.command=python serve.py --stop: 4096")
	require.NoError(t, err)
	entity, err = cfg.servedEntity("3", commandPackage)
	require.NoError(t, err)
	assert.Equal(t, "python serve.py --stop: 4096", entity.Command)
}

// The server takes a command only in place of one the version was registered with.
func TestServeConfigRefusesACommandForAVersionWithoutOne(t *testing.T) {
	cfg, err := loadServeConfigText(t, commandServeConfig)
	require.NoError(t, err)
	for _, pkg := range []versionPackage{dedicatedPackage, otherPackage} {
		_, err = cfg.servedEntity("3", pkg)
		assert.EqualError(t, err, "engine.command can't be set: version 3 of main.models.qwen wasn't registered with a command, so there is none to replace; leave engine out")
	}
}

func TestServeConfigEngineValidation(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		wantErr string
	}{
		{
			name:    "engine without a command",
			text:    minimalServeConfig + "engine: {}\n",
			wantErr: "engine.command is required when engine is set: the shell command that starts the model server in place of the one the version was registered with; remove engine to serve the registered command",
		},
		{
			// A template that left the command blank must not serve the registered one.
			name:    "a command with no value",
			text:    minimalServeConfig + "engine:\n  command:\n",
			wantErr: "engine.command is required when engine is set",
		},
		{
			// YAML reads an engine with every field commented out as no engine.
			name:    "an engine with no value",
			text:    minimalServeConfig + "engine:\n  # command: python serve.py\n",
			wantErr: "engine is empty: set engine.command, or remove engine to start the command the version was registered with",
		},
		{
			name:    "a command of spaces",
			text:    minimalServeConfig + "engine: {command: \"  \"}\n",
			wantErr: "engine.command cannot be empty; remove engine to serve the command the version was registered with",
		},
		{
			name:    "a command over the limit of a registered one",
			text:    minimalServeConfig + "engine: {command: " + strings.Repeat("x", maxServingCommandChars+1) + "}\n",
			wantErr: "engine.command must be at most 32768 characters, got 32769",
		},
		{
			// Only the command can differ at serve time.
			name:    "another field of a registration's engine",
			text:    commandServeConfig + "  task: llm/v1/embeddings\n",
			wantErr: `unknown field "engine.task"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadServeConfigText(t, tt.text)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}
