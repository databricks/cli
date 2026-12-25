package aircmd

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/cmd/air/internal/airio"
)

// This file defines the `air serve` YAML schema and its validation. Only the model
// and the endpoint are required: the kind of compute and its defaults follow from
// how the version was registered, which air serve reads from the version.

// Compute modes, as compute.mode names them.
const (
	modeLatencySensitive    = "latency_sensitive"
	modeThroughputOptimized = "throughput_optimized"
)

// computeModes lists the modes in the order errors name them.
var computeModes = []string{modeLatencySensitive, modeThroughputOptimized}

// modeProfiles are the dedicated compute profiles the modes select.
var modeProfiles = map[string]string{
	modeLatencySensitive:    "COMPUTE_PROFILE_LOW_LATENCY",
	modeThroughputOptimized: "COMPUTE_PROFILE_THROUGHPUT",
}

// acceleratorCPU is the accelerator_type of a replica without a GPU, which a command
// isn't served on: its environment is registered for a GPU.
const acceleratorCPU = "CPU"

// Compute a version gets when the file leaves it out.
const (
	defaultMode = modeLatencySensitive
	// defaultCommandAccelerator serves a version registered with a command, and CPU
	// any other version that isn't a dedicated checkpoint.
	defaultCommandAccelerator = "GPU_1xA10"
	defaultReplicas           = 1
	defaultModelUnits         = 600
)

// servingShape is a replica of serving compute the server offers: what it runs on,
// and the workload type that serves it. fixedScale is set when the endpoint can't
// scale: the server refuses scale to zero and a range of replicas on H100.
type servingShape struct {
	accelerator  string
	workloadType string
	fixedScale   bool
}

// servingShapes lists the replicas a version can be served on, in the order errors
// name them.
var servingShapes = []servingShape{
	{"GPU_1xA10", "GPU_MEDIUM", false},
	{"GPU_4xA10", "MULTIGPU_MEDIUM", false},
	{"GPU_8xA10", "GPU_MEDIUM_8", false},
	{"GPU_1xH100", "GPU_XLARGE", true},
	{"GPU_8xH100", "GPU_XLARGE_8", true},
	{"GPU_1xRTX6000", "GPU_LARGE_RTX", false},
	{acceleratorCPU, workloadTypeCPU, false},
}

// concurrencyPerReplica is the provisioned concurrency one replica of each workload
// type in servingShapes serves. The endpoint takes its scale as concurrency, and the
// server runs concurrency / concurrencyPerReplica replicas.
const concurrencyPerReplica = 4

// replicaLimit keeps a replica count's concurrency within the API's 32-bit field. The
// server's own limit, 512 concurrency unless a workspace's is raised, is lower.
const replicaLimit = math.MaxInt32 / concurrencyPerReplica

// serveConfig is the `air serve` YAML schema: a version of a Unity Catalog model to
// serve on an endpoint.
type serveConfig struct {
	UCModel      string  `yaml:"uc_model" help:"Unity Catalog model to serve a version of, as <catalog>.<schema>.<model>." required:"yes"`
	Endpoint     string  `yaml:"endpoint_name" help:"Serving endpoint to serve the version on. It is created if it doesn't exist. An endpoint that serves one version of uc_model is updated to serve this version instead, on the compute in this file, or the compute it has if the file names none; air serve doesn't change an endpoint that serves anything else." required:"yes"`
	ModelVersion *string `yaml:"model_version" help:"Version of uc_model to serve. Leave it out to serve its newest READY version."`
	// Only the command can differ at serve time: the environment and the task are
	// the version's.
	Engine *serveEngineConfig `yaml:"engine" help:"The model server of a version registered with engine, where it should differ from the one the version was registered with. Without engine, the endpoint starts the command the version was registered with."`
	// TODO: env_variables, with {{secrets/scope/key}} values for secrets, set on the
	// served entity.
	Compute *serveComputeConfig `yaml:"compute" help:"Compute to serve on: replicas in gpu, or model_units for a checkpoint registered without engine, which is served with dedicated inference. Without compute, or with a compute block that sets nothing, an endpoint that serves one version of uc_model keeps the compute it has, and a new endpoint, or one serving nothing, gets the default for the version. With it, the endpoint gets this compute, and a field left out takes its default."`
}

// serveEngineConfig is the `engine` block. A dry run's JSON plan reports it under the
// same names.
type serveEngineConfig struct {
	Command *string `yaml:"command" json:"command,omitempty" shell:"yes" required:"yes" help:"Shell command that starts the model server on port 8080, in place of the command the version was registered with. It changes the command without registering the version again: it runs in the version's registered environment, from the same directory, and serves the same task. Only for a version registered with engine. The version keeps its registered command, which the endpoint starts again once air serve runs without engine.command. The endpoint stores the command in plain text, as its environment variable DATABRICKS_SERVING_CUSTOM_ENTRYPOINT_OVERRIDE, so anyone who can view the endpoint can read it: keep credentials out of it."`
}

// serveComputeConfig is the `compute` block. A dry run's JSON plan reports it under
// the same names.
type serveComputeConfig struct {
	Mode       *string                `yaml:"mode" json:"mode,omitempty" help:"For a checkpoint registered without engine, which is served with dedicated inference: latency_sensitive (the default) selects a compute profile tuned for time to first token, and throughput_optimized one tuned for throughput. Case-insensitive. Replicas have no mode yet, so it can't be set with gpu."`
	GPU        *serveGPUConfig        `yaml:"gpu" json:"gpu,omitempty" help:"Replicas to serve on. Not for a checkpoint registered without engine."`
	ModelUnits *serveModelUnitsConfig `yaml:"model_units" json:"model_units,omitempty" help:"Dedicated compute for a checkpoint registered without engine."`
}

// serveGPUConfig is the `compute.gpu` block.
type serveGPUConfig struct {
	AcceleratorType *string      `yaml:"accelerator_type" json:"accelerator_type,omitempty" help:"What each replica runs on: GPU_1xA10, GPU_4xA10, GPU_8xA10, GPU_1xH100, GPU_8xH100, GPU_1xRTX6000, or CPU for a version not registered with a command (default: GPU_1xA10 for a version registered with a command, CPU for any other)."`
	MinReplicas     *wholeNumber `yaml:"min_replicas" json:"min_replicas,omitempty" help:"Fewest replicas the endpoint scales down to: 0 or more (default: 1). With 0, the endpoint scales to zero when it isn't queried. A version registered with a command runs on a fixed number of replicas, so it must equal max_replicas; air serve also sends a minimum of 0 as is, which Model Serving refuses unless the workspace lets such an endpoint scale to zero. On GPU_1xH100 and GPU_8xH100 it must equal max_replicas, because endpoints there don't scale."`
	MaxReplicas     *wholeNumber `yaml:"max_replicas" json:"max_replicas,omitempty" help:"Most replicas the endpoint scales up to: at least 1, and at least min_replicas (default: min_replicas, or 1). Model Serving allows 128 unless your workspace's limit was raised. For a version registered with a command, set min_replicas and max_replicas to the same count."`
}

// serveModelUnitsConfig is the `compute.model_units` block.
type serveModelUnitsConfig struct {
	MinUnits        *wholeNumber `yaml:"min_units" json:"min_units,omitempty" help:"Model units to provision, above 0 (default: 600). Dedicated endpoints don't scale yet, so min_units and max_units must be equal when both are set."`
	MaxUnits        *wholeNumber `yaml:"max_units" json:"max_units,omitempty" help:"Model units to scale up to. Dedicated endpoints don't scale yet, so it must equal min_units when both are set."`
	ReservationTerm *string      `yaml:"reservation_term" json:"reservation_term,omitempty" help:"Commitment term of the provisioned units, such as ONE_MONTH. Not supported yet: dedicated endpoints don't accept a commitment term, so a file that sets it is refused before anything changes."`
}

// validate checks the whole config without the version, returning the first
// failure. Fields are checked in declaration order to keep errors stable.
func (c *serveConfig) validate() error {
	if err := validateUCModelName(c.UCModel, "uc_model", servedVersionHint); err != nil {
		return err
	}
	if c.Endpoint == "" {
		return errors.New("endpoint_name is required: set the serving endpoint to serve on")
	}
	if err := validateEndpointNamePath(c.Endpoint); err != nil {
		return err
	}
	if c.ModelVersion != nil && !modelVersionRe().MatchString(*c.ModelVersion) {
		return fmt.Errorf("model_version must be a model version number such as 3, got %q", *c.ModelVersion)
	}
	if c.Engine != nil {
		if err := c.Engine.validate(); err != nil {
			return err
		}
	}
	if c.Compute == nil {
		return nil
	}
	return c.Compute.validate()
}

// validate checks the engine block, which is there only to set a command.
func (e *serveEngineConfig) validate() error {
	switch {
	case e.Command == nil:
		return errors.New("engine.command is required when engine is set: the shell command that starts the model server in place of the one the version was registered with; remove engine to serve the registered command")
	case strings.TrimSpace(*e.Command) == "":
		return errors.New("engine.command cannot be empty; remove engine to serve the command the version was registered with")
	}
	return nil
}

func (c *serveComputeConfig) validate() error {
	if _, err := c.mode(); err != nil {
		return err
	}
	if c.GPU != nil && c.ModelUnits != nil {
		return errors.New("compute can set gpu or model_units, not both: model_units is for a checkpoint registered without engine, and gpu for any other version")
	}
	if c.GPU != nil && c.Mode != nil {
		return errors.New("compute.mode can't be set with compute.gpu: it selects the profile of dedicated inference, and replicas have no mode yet")
	}
	if c.GPU != nil {
		if _, err := c.GPU.shape(defaultCommandAccelerator); err != nil {
			return err
		}
	}
	if c.ModelUnits != nil {
		_, err := c.ModelUnits.units()
		return err
	}
	return nil
}

// mode is compute.mode, lowercase, or the default mode when it isn't set.
func (c *serveComputeConfig) mode() (string, error) {
	if c == nil || c.Mode == nil {
		return defaultMode, nil
	}
	mode := strings.ToLower(*c.Mode)
	if !slices.Contains(computeModes, mode) {
		return "", fmt.Errorf("compute.mode must be one of %s, got %q", strings.Join(computeModes, ", "), *c.Mode)
	}
	return mode, nil
}

// replicaCount is n as an error quotes min_replicas: marked as the default when the
// config doesn't set it, so a config that sets only max_replicas is told where
// the other number is from.
func replicaCount(n int, defaulted bool) string {
	if defaulted {
		return strconv.Itoa(n) + " (its default)"
	}
	return strconv.Itoa(n)
}

// shape returns the serving compute compute.gpu asks for, with accelerator as the
// accelerator when it sets none. A nil block takes every default.
func (g *serveGPUConfig) shape(accelerator string) (servingCompute, error) {
	var gpu serveGPUConfig
	if g != nil {
		gpu = *g
	}
	if gpu.AcceleratorType != nil {
		accelerator = *gpu.AcceleratorType
	}
	minReplicas := defaultReplicas
	if gpu.MinReplicas != nil {
		minReplicas = int(*gpu.MinReplicas)
	}
	// An unset maximum follows the minimum, so min_replicas: 2 alone serves 2.
	maxReplicas := max(minReplicas, defaultReplicas)
	if gpu.MaxReplicas != nil {
		maxReplicas = int(*gpu.MaxReplicas)
	}
	i := slices.IndexFunc(servingShapes, func(s servingShape) bool { return s.accelerator == accelerator })
	if i < 0 {
		return servingCompute{}, fmt.Errorf("compute.gpu.accelerator_type must be one of %s, got %q", acceleratorNames(), accelerator)
	}
	shape := servingShapes[i]
	switch {
	case minReplicas < 0:
		return servingCompute{}, fmt.Errorf("compute.gpu.min_replicas must be 0 or more, got %d", minReplicas)
	case minReplicas > replicaLimit:
		return servingCompute{}, fmt.Errorf("compute.gpu.min_replicas must be at most %d, got %d", replicaLimit, minReplicas)
	case maxReplicas < 1:
		return servingCompute{}, fmt.Errorf("compute.gpu.max_replicas must be at least 1, got %d", maxReplicas)
	case maxReplicas > replicaLimit:
		return servingCompute{}, fmt.Errorf("compute.gpu.max_replicas must be at most %d, got %d", replicaLimit, maxReplicas)
	case minReplicas > maxReplicas:
		return servingCompute{}, fmt.Errorf("compute.gpu.min_replicas must be at most max_replicas, got %d and %d", minReplicas, maxReplicas)
	case shape.fixedScale && minReplicas != maxReplicas:
		return servingCompute{}, fmt.Errorf("compute.gpu.min_replicas must equal max_replicas on %s, because endpoints there don't scale; got %s and %d. Set both to the count you want", shape.accelerator, replicaCount(minReplicas, gpu.MinReplicas == nil), maxReplicas)
	}
	return servingCompute{
		WorkloadType:   shape.workloadType,
		MinConcurrency: minReplicas * concurrencyPerReplica,
		MaxConcurrency: maxReplicas * concurrencyPerReplica,
		ScaleToZero:    minReplicas == 0,
	}, nil
}

// acceleratorNames lists the accelerator types serving compute supports.
func acceleratorNames() string {
	names := make([]string, 0, len(servingShapes))
	for _, shape := range servingShapes {
		names = append(names, shape.accelerator)
	}
	return strings.Join(names, ", ")
}

// units is the model units compute.model_units asks for. A nil block takes the
// default. Dedicated endpoints take a single size, so a range is refused.
func (m *serveModelUnitsConfig) units() (int64, error) {
	if m == nil {
		return defaultModelUnits, nil
	}
	// TODO: a range and a commitment term, once dedicated endpoints accept them.
	if m.ReservationTerm != nil {
		return 0, errors.New("compute.model_units.reservation_term isn't supported yet: dedicated endpoints don't accept a commitment term; leave it out")
	}
	units := wholeNumber(defaultModelUnits)
	switch {
	case m.MinUnits != nil && m.MaxUnits != nil && *m.MinUnits != *m.MaxUnits:
		return 0, fmt.Errorf("compute.model_units.min_units must equal max_units, because dedicated endpoints don't scale yet; got %d and %d", *m.MinUnits, *m.MaxUnits)
	case m.MinUnits != nil:
		units = *m.MinUnits
	case m.MaxUnits != nil:
		units = *m.MaxUnits
	}
	if units <= 0 {
		return 0, fmt.Errorf("compute.model_units must be above 0, got %d", units)
	}
	return int64(units), nil
}

// namesCompute reports whether the config names compute. A compute block with
// nothing in it names none.
func (c *serveConfig) namesCompute() bool {
	return c.Compute != nil && *c.Compute != serveComputeConfig{}
}

// defaultCompute is the compute a new endpoint gets when the config names none, for
// each kind of version. It is a compute block, so it reads like the file's, and it
// is what a dry run's plan reports.
type defaultCompute struct {
	// Command is for a version registered with a command.
	Command serveComputeConfig `json:"command"`
	// Dedicated is for a checkpoint registered without engine, served with dedicated
	// inference.
	Dedicated serveComputeConfig `json:"dedicated"`
	// Other is for any other version: one replica on CPU.
	Other serveComputeConfig `json:"other"`
}

// forVersion is the default compute of the kind of version pkg describes, as
// servedEntity takes it when the config names none: dedicated for a checkpoint
// registered without engine, the command's for a version served by its command,
// and the other's for any other version.
func (d defaultCompute) forVersion(pkg versionPackage) serveComputeConfig {
	switch {
	case pkg.dedicated:
		return d.Dedicated
	case pkg.command:
		return d.Command
	}
	return d.Other
}

// defaultComputeForKinds is the default compute of each kind of version, from the
// defaults above. It is what a dry run's plan reports and what serving sends when
// the config names none.
func defaultComputeForKinds() defaultCompute {
	replicas := func(accelerator string) serveComputeConfig {
		minReplicas, maxReplicas := wholeNumber(defaultReplicas), wholeNumber(defaultReplicas)
		return serveComputeConfig{GPU: &serveGPUConfig{AcceleratorType: &accelerator, MinReplicas: &minReplicas, MaxReplicas: &maxReplicas}}
	}
	mode := defaultMode
	minUnits, maxUnits := wholeNumber(defaultModelUnits), wholeNumber(defaultModelUnits)
	return defaultCompute{
		Command:   replicas(defaultCommandAccelerator),
		Dedicated: serveComputeConfig{Mode: &mode, ModelUnits: &serveModelUnitsConfig{MinUnits: &minUnits, MaxUnits: &maxUnits}},
		Other:     replicas(acceleratorCPU),
	}
}

// describeDefaultCompute says defaultComputeForKinds in words, one kind to a line, for
// a dry run's text. The replica count comes from defaultReplicas, as the defaults do.
func describeDefaultCompute() []string {
	replicas := fmt.Sprintf("%d %s", defaultReplicas, airio.Plural(defaultReplicas, "replica", "replicas"))
	return []string{
		fmt.Sprintf("%s with %s for a version registered with a command.", defaultCommandAccelerator, replicas),
		fmt.Sprintf("%d model units in %s mode for a checkpoint registered without engine.", defaultModelUnits, defaultMode),
		fmt.Sprintf("%s with %s for any other version.", acceleratorCPU, replicas),
	}
}

// servedEntity is the entity the endpoint serves for version, which pkg describes:
// dedicated compute for a dedicated checkpoint, and serving compute for any other
// version. A compute block of the other kind is refused.
func (c *serveConfig) servedEntity(version string, pkg versionPackage) (servedEntity, error) {
	entity := servedEntity{EntityName: c.UCModel, EntityVersion: version, KeepCompute: !c.namesCompute()}
	var compute serveComputeConfig
	if c.Compute != nil {
		compute = *c.Compute
	}
	if !c.namesCompute() {
		// The default for the kind, the block the dry run's plan reports. The
		// validation below then reads it as it reads a file's block.
		compute = defaultComputeForKinds().forVersion(pkg)
	}
	described := fmt.Sprintf("version %s of %s", version, c.UCModel)
	if c.Engine != nil {
		// The server takes a command only in place of one the version already has.
		if !pkg.command {
			return servedEntity{}, fmt.Errorf("engine.command can't be set: %s wasn't registered with a command, so there is none to replace; leave engine out", described)
		}
		entity.Command = *c.Engine.Command
	}
	if pkg.dedicated {
		if compute.GPU != nil {
			return servedEntity{}, fmt.Errorf("compute.gpu can't be set: %s is a checkpoint registered without engine, which is served with dedicated inference; set compute.model_units, or leave compute out", described)
		}
		mode, err := compute.mode()
		if err != nil {
			return servedEntity{}, err
		}
		units, err := compute.ModelUnits.units()
		if err != nil {
			return servedEntity{}, err
		}
		entity.Dedicated = &dedicatedCompute{ComputeProfile: modeProfiles[mode], ProvisionedModelUnits: units}
		return entity, nil
	}
	if compute.ModelUnits != nil {
		return servedEntity{}, fmt.Errorf("compute.model_units can't be set: it's for a checkpoint registered without engine, and %s isn't one; set compute.gpu, or leave compute out", described)
	}
	if compute.Mode != nil {
		return servedEntity{}, fmt.Errorf("compute.mode can't be set: %s is served on replicas, which have no mode yet; leave it out", described)
	}
	accelerator := acceleratorCPU
	if pkg.command {
		accelerator = defaultCommandAccelerator
		if compute.GPU != nil && compute.GPU.AcceleratorType != nil && *compute.GPU.AcceleratorType == acceleratorCPU {
			return servedEntity{}, fmt.Errorf("compute.gpu.accelerator_type can't be CPU: %s is served by its command, whose environment is registered for a GPU", described)
		}
	}
	serving, err := compute.GPU.shape(accelerator)
	if err != nil {
		return servedEntity{}, err
	}
	// Model Serving runs a version served by its command on a fixed number of
	// replicas. Some workspaces also let it scale between none and all of them,
	// which only the server knows, so a minimum of 0 is left for it to judge.
	if pkg.command && serving.MinConcurrency != 0 && serving.MinConcurrency != serving.MaxConcurrency {
		minReplicas := replicaCount(serving.MinConcurrency/concurrencyPerReplica, compute.GPU == nil || compute.GPU.MinReplicas == nil)
		return servedEntity{}, fmt.Errorf("compute.gpu.min_replicas must equal max_replicas, got %s and %d: %s is served by its command, which Model Serving runs on a fixed number of replicas. Set both to the count you want, or min_replicas to 0 where your workspace lets such an endpoint scale to zero", minReplicas, serving.MaxConcurrency/concurrencyPerReplica, described)
	}
	entity.Serving = serving
	entity.FixedReplicas = pkg.command
	return entity, nil
}

// serveSchema is the reflection walk over serveConfig, shared by
// `air serve -h config.<field>` and --override path validation.
func serveSchema() configField {
	return configField{
		path: configHelpRoot,
		help: `Serving YAML schema. For details on a field, pass its path to -h, for example:

    databricks air serve -h config.compute

  The newest READY version, on the endpoint's compute, or the default if it is new:
    uc_model: main.serving.qwen30b_sglang
    endpoint_name: qwen3-30b-sglang

  A version on replicas of your choice:
    uc_model: main.serving.qwen30b_sglang
    endpoint_name: qwen3-30b-sglang
    model_version: 3
    compute:
      gpu:
        accelerator_type: GPU_1xA10
        min_replicas: 2
        max_replicas: 2

  A version registered with engine, started by another command:
    uc_model: main.serving.qwen30b_sglang
    endpoint_name: qwen3-30b-sglang
    engine:
      command: python -m sglang.launch_server --model-path qwen3_30b_a3b --context-length 16384 --host 0.0.0.0 --port 8080

  A checkpoint registered without engine, on dedicated inference:
    uc_model: main.serving.gemma4
    endpoint_name: gemma4
    compute:
      mode: throughput_optimized
      model_units:
        min_units: 600
        max_units: 600`,
		children: describeStruct(reflect.TypeFor[serveConfig](), configHelpRoot),
	}
}
