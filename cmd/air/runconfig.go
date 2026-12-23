package aircmd

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/textutil"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v4"
)

// This file ports the run YAML schema and its structural validation from the
// Python CLI's sdk/config.py. "Structural" means types, required fields, and
// format/cross-field rules that need no workspace access. Online checks (e.g.
// GPU availability) and git/filesystem checks run at launch time and are
// intentionally not ported here.
//
// Divergences from the Python schema: compute.node_pool_id / compute.pool_name
// (see compute.go) and the top-level `priority` field are dropped because AIR
// does not support node-pool placement. priority is a pool-queue-ordering knob,
// so it goes with the pool fields.

// REGEX_TASK_KEY_CHARS: ASCII alphanumeric, hyphen, underscore only (no periods).
// Explicit ASCII class, not \w: \w matches Unicode letters that the ASCII-only
// Jobs API task_key rejects.
var taskKeyRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z0-9_-]+$`) })

// gitRefRe guards the branch name against command injection (it flows into git
// exec args). Only safe ref characters are allowed.
var gitRefRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[\w./-]+$`) })

// Canonical UUID (8-4-4-4-12 hex). Usage policy ids are server-generated UUIDs,
// so an obviously-wrong value (e.g. a policy name pasted into usage_policy_id)
// is rejected up front with a hint pointing at usage_policy_name.
var uuidRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
})

// Unity Catalog image paths are submitted as <catalog>.<schema>.<image>:<tag>.
// Keep validation structural only here: object existence and permissions are
// workspace checks performed by the backend.
var unityCatalogImageRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[^.:\s]+\.[^.:\s]+\.[^.:\s]+:[^:\s]+$`) })

var containerNameRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z]([-a-z0-9]{0,30}[a-z0-9])?$`) })

var secretTemplateRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^\{\{secrets/([^/{}]+)/([^/{}]+)\}\}$`) })

var inlineEnvVarNameRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`) })

// Delivery modes for env_variables_delivery.
const (
	// envDeliverySidecar is the default: the plain set goes to the launcher's
	// env_vars.json only.
	envDeliverySidecar = "sidecar"
	// envDeliveryJobsAPI additionally sends the plain set in the submitted
	// run's Jobs payload.
	envDeliveryJobsAPI = "jobs_api"
)

// Inline-delivery limits the launcher sidecar does not enforce: the Jobs
// environment-variables entry caps 20 variables and 512-character values, and
// the backend adds ENABLE_V1_SP_API to the plain set itself, leaving 19.
// Names follow the runtime's Linux env convention.
const (
	maxInlineEnvVars           = 19
	maxInlineEnvVarNameLength  = 63
	maxInlineEnvVarValueLength = 512
)

// deliversEnvVariablesInline reports whether the plain set also rides the Jobs
// payload: the scheduler reads AI Runtime native ingress only from task env,
// which the sidecar alone cannot provide.
func (c *runConfig) deliversEnvVariablesInline() bool {
	return c.EnvVariablesDelivery == envDeliveryJobsAPI
}

// validateInlineEnvVariables enforces the stricter limits of Jobs-API delivery,
// which the sidecar path does not have: variable count, name convention, and
// value length, plus no whole {{secrets/...}} value, which the backend would
// read as an inline secret instead of the secret sidecar.
func validateInlineEnvVariables(vars map[string]string) error {
	if len(vars) > maxInlineEnvVars {
		return fmt.Errorf("env_variables: jobs_api delivery allows at most %d variables (the backend adds ENABLE_V1_SP_API itself), got %d; remove some variables or set env_variables_delivery: sidecar (the default), which has no such limits", maxInlineEnvVars, len(vars))
	}
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		if len(name) > maxInlineEnvVarNameLength || !inlineEnvVarNameRe().MatchString(name) {
			return fmt.Errorf("env_variables.%s: jobs_api-delivered variable names must match ^[A-Z][A-Z0-9_]*$ with at most %d characters; rename it or set env_variables_delivery: sidecar (the default), which has no such limits", name, maxInlineEnvVarNameLength)
		}
		if len(vars[name]) > maxInlineEnvVarValueLength {
			return fmt.Errorf("env_variables.%s: jobs_api-delivered variable values must be at most %d characters, got %d; shorten it or set env_variables_delivery: sidecar (the default), which has no such limits", name, maxInlineEnvVarValueLength, len(vars[name]))
		}
		if secretTemplateRe().MatchString(vars[name]) {
			return fmt.Errorf("env_variables.%s: a jobs_api-delivered value cannot be a {{secrets/...}} reference; use secrets: instead, or set env_variables_delivery: sidecar (the default), which has no such limits", name)
		}
	}
	return nil
}

// aiRuntimeIngressEnvVar is the variable AI Runtime native ingress keys off.
// The scheduler reads it only from Jobs-API-delivered env, so this name is
// referenced solely by envIngressDeliveryWarning.
const aiRuntimeIngressEnvVar = "ENABLE_AIR_MODEL_SERVER"

// envIngressDeliveryWarning returns a warning when the config sets
// ENABLE_AIR_MODEL_SERVER=true while env_variables keep using the default
// sidecar delivery, which the scheduler does not read for native ingress; ""
// otherwise.
func envIngressDeliveryWarning(cfg *runConfig) string {
	if cfg.deliversEnvVariablesInline() {
		return ""
	}
	value, ok := cfg.EnvVariables[aiRuntimeIngressEnvVar]
	if !ok || !strings.EqualFold(strings.TrimSpace(value), "true") {
		return ""
	}
	return "Warning: ENABLE_AIR_MODEL_SERVER=true does not enable AI Runtime native ingress while env variables are delivered via the launcher sidecar; set env_variables_delivery: jobs_api to send them through the Jobs API."
}

// runConfig is the top-level run YAML schema: experiment_name + compute /
// environment / code_source plus the command and run options.
type runConfig struct {
	ExperimentName       string             `yaml:"experiment_name" help:"Name of the experiment. Becomes the Jobs API task key: max 100 characters, alphanumerics, hyphens, and underscores only." required:"yes" group:"Workload"`
	Compute              *computeConfig     `yaml:"compute" help:"Which accelerators to run on and how many." required:"yes" group:"Workload"`
	Environment          *environmentConfig `yaml:"environment" help:"Python dependencies, runtime version, or a Unity Catalog image for a single-command run." group:"Workload"`
	Command              *string            `yaml:"command" shell:"yes" help:"Shell command run with bash -euo pipefail to start the workload. Mutually exclusive with containers. Max 1000 lines; move longer logic into a script under code_source." required:"unless containers is set" group:"Workload"`
	Containers           []containerConfig  `yaml:"containers" help:"Rank-partitioned containers for heterogeneous workloads. Mutually exclusive with command." group:"Workload"`
	EnvVariables         map[string]string  `yaml:"env_variables" help:"Plain environment variables, as NAME: value. A name here cannot also appear in secrets." group:"Workload"`
	EnvVariablesDelivery string             `yaml:"env_variables_delivery" help:"Delivery path for plain env_variables. 'sidecar' (default) writes them to the launcher's env_vars.json only; 'jobs_api' also sends them in the submitted run's Jobs payload, which AI Runtime native ingress requires. Jobs-API delivery enforces inline limits: at most 19 variables, names matching ^[A-Z][A-Z0-9_]*$ (at most 63 characters), and values of at most 512 characters." hidden:"yes" group:"Workload"`
	Secrets              map[string]string  `yaml:"secrets" help:"Environment variables sourced from secrets, as NAME: scope/key." group:"Workload"`
	CodeSource           *codeSourceConfig  `yaml:"code_source" help:"Local code to upload and make available to the run." group:"Workload"`
	// MaxRetries defaults to 3 when unset; default-filling is a normalization
	// concern handled at launch, so a nil pointer is left as-is here.
	MaxRetries                *int           `yaml:"max_retries" help:"How many times to retry a failed run. Must be >= 0. Defaults to 3 when unset." group:"Execution"`
	TimeoutMinutes            *int           `yaml:"timeout_minutes" help:"Wall-clock limit for the run in minutes. Must be >= 1." group:"Execution"`
	IdempotencyToken          *string        `yaml:"idempotency_token" help:"Reuse token: a repeat submission with the same token returns the existing run instead of starting another. Max 64 characters." group:"Execution"`
	Parameters                map[string]any `yaml:"parameters" help:"Free-form values written as YAML to $HYPERPARAMETERS_PATH. Nested structures are allowed. When using Python's yaml.safe_load, very small or large floats such as 0.00002 or 1e6 may be returned as strings; convert them with float() after loading." group:"Workload"`
	MLflowRunName             *string        `yaml:"mlflow_run_name" help:"Name for the MLflow run. Max 100 characters, alphanumerics, hyphens, and underscores only." group:"MLflow tracking"`
	MLflowExperimentDirectory *string        `yaml:"mlflow_experiment_directory" help:"Workspace directory holding the MLflow experiment. Must start with /Workspace." group:"MLflow tracking"`
	MLflowArtifactLocation    *string        `yaml:"mlflow_artifact_location" help:"DBFS location where MLflow artifacts are written. A /Volumes path is normalized to dbfs:/Volumes/... ." group:"MLflow tracking"`
	Permissions               []permission   `yaml:"permissions" help:"Who may view or manage the run, as a list of principal plus level grants." group:"Access and cost attribution"`
	UsagePolicyName           *string        `yaml:"usage_policy_name" help:"Usage policy to attribute the run's usage to, by name. Max 127 characters. Mutually exclusive with usage_policy_id." group:"Access and cost attribution"`
	UsagePolicyID             *string        `yaml:"usage_policy_id" help:"Usage policy to attribute the run's usage to, by id. Mutually exclusive with usage_policy_name." group:"Access and cost attribution"`

	// artifactYAML is the source-derived config serialized for upload after overrides.
	artifactYAML []byte
	// interactive is set by `air ssh` only, never from YAML: it runs the task as an
	// interactive session the user connects to.
	interactive *interactiveSettings
}

// validate runs structural validation over the whole config, returning the first
// failure. Fields are checked in declaration order to keep error output stable.
func (c *runConfig) validate() error {
	return c.validateFor(false)
}

// validateFor validates c; sshSession validates it for `air ssh`. A user command or containers are
// refused there: the session's only command is the no-op setup script makeInteractive adds, and
// commands run over SSH.
func (c *runConfig) validateFor(sshSession bool) error {
	var first error
	c.checkFields(sshSession, nil, func(err error) bool {
		first = err
		return false
	})
	return first
}

// checkFields runs the same rules for submission and dry-run. report returns
// whether to continue after an error. Dry-run marks inputs it could not decode
// or whose missing value is already explained by an unknown-field diagnostic.
func (c *runConfig) checkFields(sshSession bool, unavailable map[string]bool, report func(error) bool) {
	if !unavailable["experiment_name"] {
		if err := validateExperimentName(c.ExperimentName); err != nil && !report(err) {
			return
		}
	}

	nodeCount := 0
	if !unavailable["compute"] {
		if c.Compute == nil {
			if !report(errors.New("compute: section is required")) {
				return
			}
		} else {
			var keepGoing bool
			nodeCount, keepGoing = c.Compute.checkFields(unavailable, report)
			if !keepGoing {
				return
			}
		}
	}

	if !unavailable["environment"] && c.Environment != nil {
		if err := c.Environment.validate(); err != nil && !report(err) {
			return
		}
	}

	if sshSession && c.Command != nil {
		if !report(errors.New("command cannot be used with air ssh: the run starts no command, and you run commands over SSH")) {
			return
		}
	}
	if sshSession && len(c.Containers) > 0 {
		if !report(errors.New("containers cannot be used with air ssh: the run starts no command, and you run commands over SSH")) {
			return
		}
	}
	// Before the range checks below, so an air ssh config gets the refusal rather than a range
	// error for a field it can't use at all.
	if sshSession {
		if err := refuseSSHRunFields(c); err != nil && !report(err) {
			return
		}
	}
	if !unavailable["command"] && !unavailable["containers"] {
		switch {
		case !sshSession && c.Command == nil && len(c.Containers) == 0:
			if !report(errors.New("command is required when containers is not set")) {
				return
			}
		case c.Command != nil && len(c.Containers) > 0:
			if !report(errors.New("command and containers are mutually exclusive; set only one")) {
				return
			}
		}
	}
	if !unavailable["command"] && c.Command != nil {
		if err := validateCommand(*c.Command); err != nil && !report(err) {
			return
		}
	}
	if !unavailable["containers"] && len(c.Containers) > 0 {
		if !unavailable["environment"] && c.Environment != nil && c.Environment.UnityCatalogImage != "" {
			if !report(errors.New("environment.unity_catalog_image cannot be used with containers; set unity_catalog_image on every container")) {
				return
			}
		}
		if !c.checkContainers(nodeCount, unavailable, report) {
			return
		}
	}

	if !unavailable["secrets"] && !checkSecretRefs(c.Secrets, report) {
		return
	}

	// A name can't be both a plain env var and a secret: the precedence would be
	// ambiguous and could leak the secret. Sorted for a stable error.
	if !unavailable["env_variables"] && !unavailable["secrets"] {
		for _, name := range slices.Sorted(maps.Keys(c.EnvVariables)) {
			if _, ok := c.Secrets[name]; ok && !report(fmt.Errorf("%q is set in both env_variables and secrets; remove it from one", name)) {
				return
			}
		}
	}

	if !unavailable["env_variables_delivery"] {
		// An unknown delivery value would silently fall back to the sidecar.
		switch c.EnvVariablesDelivery {
		case "", envDeliverySidecar:
		case envDeliveryJobsAPI:
			// Jobs-API delivery carries limits the sidecar path does not have; checking
			// here rejects it for --dry-run too.
			if !unavailable["env_variables"] {
				if err := validateInlineEnvVariables(c.EnvVariables); err != nil && !report(err) {
					return
				}
			}
		default:
			if !report(fmt.Errorf("env_variables_delivery must be 'sidecar' or 'jobs_api', got %q", c.EnvVariablesDelivery)) {
				return
			}
		}
	}

	if !unavailable["code_source"] && c.CodeSource != nil {
		if err := c.CodeSource.validate(unavailable); err != nil && !report(err) {
			return
		}
	}

	if !unavailable["max_retries"] && c.MaxRetries != nil && *c.MaxRetries < 0 {
		if !report(fmt.Errorf("max_retries must be >= 0, got %d", *c.MaxRetries)) {
			return
		}
	}

	if !unavailable["timeout_minutes"] && c.TimeoutMinutes != nil && *c.TimeoutMinutes < 1 {
		if !report(fmt.Errorf("timeout_minutes must be >= 1, got %d", *c.TimeoutMinutes)) {
			return
		}
	}

	if !unavailable["idempotency_token"] && c.IdempotencyToken != nil {
		v := strings.TrimSpace(*c.IdempotencyToken)
		switch {
		case v == "":
			if !report(errors.New("idempotency_token cannot be empty")) {
				return
			}
		case len(v) > 64:
			if !report(errors.New("idempotency_token must be 64 characters or less")) {
				return
			}
		}
	}

	if !unavailable["mlflow_run_name"] && c.MLflowRunName != nil {
		v := strings.TrimSpace(*c.MLflowRunName)
		switch {
		case v == "":
			if !report(errors.New("mlflow_run_name cannot be empty")) {
				return
			}
		case len(v) > 100:
			if !report(fmt.Errorf("mlflow_run_name must be 100 characters or less (got %d)", len(v))) {
				return
			}
		case !taskKeyRe().MatchString(v):
			if !report(fmt.Errorf("invalid mlflow_run_name %q: only alphanumeric characters, hyphens, and underscores are allowed", v)) {
				return
			}
		}
	}

	if !unavailable["mlflow_experiment_directory"] && c.MLflowExperimentDirectory != nil {
		v := strings.TrimSpace(*c.MLflowExperimentDirectory)
		switch {
		case v == "":
			if !report(errors.New("mlflow_experiment_directory cannot be empty")) {
				return
			}
		// MLflow experiments live under the workspace tree.
		case !strings.HasPrefix(v, "/Workspace"):
			if !report(fmt.Errorf("mlflow_experiment_directory must start with '/Workspace', got: %s", v)) {
				return
			}
		}
	}

	if !unavailable["mlflow_artifact_location"] && c.MLflowArtifactLocation != nil {
		v := strings.TrimSpace(*c.MLflowArtifactLocation)
		if strings.HasPrefix(v, "/Volumes/") {
			v = "dbfs:" + v
		}
		switch {
		case v == "":
			if !report(errors.New("mlflow_artifact_location cannot be empty")) {
				return
			}
		case !strings.HasPrefix(v, "dbfs:/"):
			if !report(fmt.Errorf("mlflow_artifact_location must be a dbfs: URI, got: %s", v)) {
				return
			}
		default:
			*c.MLflowArtifactLocation = v
		}
	}

	if !unavailable["permissions"] {
		for i := range c.Permissions {
			if err := c.Permissions[i].validate(); err != nil && !report(err) {
				return
			}
		}
	}

	// A usage policy is given by name or id, never both; the name resolves to an
	// id at launch.
	if !unavailable["usage_policy_name"] && !unavailable["usage_policy_id"] && c.UsagePolicyName != nil && c.UsagePolicyID != nil {
		if !report(errors.New("usage_policy_name and usage_policy_id are mutually exclusive; set only one")) {
			return
		}
	}
	if !unavailable["usage_policy_name"] && c.UsagePolicyName != nil {
		v := strings.TrimSpace(*c.UsagePolicyName)
		switch {
		case v == "":
			if !report(errors.New("usage_policy_name must not be empty")) {
				return
			}
		// 127 matches the server-side max_length on the policy name filter.
		case len(v) > 127:
			if !report(fmt.Errorf("usage_policy_name must be at most 127 characters, got %d", len(v))) {
				return
			}
		}
	}
	if !unavailable["usage_policy_id"] && c.UsagePolicyID != nil {
		v := strings.TrimSpace(*c.UsagePolicyID)
		switch {
		case v == "":
			report(errors.New("usage_policy_id must not be empty"))
		case !uuidRe().MatchString(v):
			report(fmt.Errorf("usage_policy_id must be a UUID (for example, '12345678-90ab-cdef-1234-567890abcdef'), got: %s. To assign a policy by name instead, use usage_policy_name", v))
		}
	}
}

// containerConfig is one rank-partitioned ContainerSpec. command is uploaded
// as command.sh and submitted as command_path; environment_variables are
// staged beside it because PuPr workspaces cannot consume the DEVELOPMENT API
// field yet.
type containerConfig struct {
	Name                 string                               `yaml:"name" help:"Unique container name: 1–32 lowercase letters, digits, or hyphens; start with a letter and end with a letter or digit." required:"yes"`
	Command              *string                              `yaml:"command" help:"Shell command run with bash -euo pipefail on every rank assigned to this container." required:"yes"`
	Ranks                []int                                `yaml:"ranks" help:"Zero-based node ranks assigned to this container." required:"yes"`
	UnityCatalogImage    string                               `yaml:"unity_catalog_image" help:"Unity Catalog image as <catalog>.<schema>.<image>:<tag>." required:"yes"`
	EnvironmentVariables *containerEnvironmentVariablesConfig `yaml:"environment_variables" help:"Environment variables scoped to this container."`
}

type containerEnvironmentVariablesConfig struct {
	Variables map[string]string `yaml:"variables" help:"Inline environment variables. Secret values use {{secrets/<scope>/<key>}}."`
	Files     []string          `yaml:"files" help:"Environment files. Not yet supported for containers by the CLI sidecar path."`
}

func (c *runConfig) checkContainers(nodeCount int, unavailable map[string]bool, report func(error) bool) bool {
	owners := map[int]string{}
	names := map[string]struct{}{}
	ranksValid := true

	for i := range c.Containers {
		container := &c.Containers[i]
		prefix := fmt.Sprintf("containers[%d]", i)
		if unavailable[prefix] {
			// This container may own a rank missing from the decoded entries.
			ranksValid = false
			continue
		}
		if container.Name != "" || !unavailable[prefix+".name"] {
			if !containerNameRe().MatchString(container.Name) {
				if !report(fmt.Errorf("%s.name must start with a lowercase letter, contain only lowercase letters, digits, or '-', end with a letter or digit, and be at most 32 characters, got %q", prefix, container.Name)) {
					return false
				}
			} else {
				if _, exists := names[container.Name]; exists && !report(fmt.Errorf("%s.name %q is duplicated; container names must be unique", prefix, container.Name)) {
					return false
				}
				names[container.Name] = struct{}{}
			}
		}
		if container.Command == nil {
			if !unavailable[prefix+".command"] && !report(fmt.Errorf("%s.command is required", prefix)) {
				return false
			}
		} else if err := validateCommand(*container.Command); err != nil && !report(fmt.Errorf("%s.command: %w", prefix, err)) {
			return false
		}
		if len(container.Ranks) == 0 {
			ranksValid = false
			if !unavailable[prefix+".ranks"] && !report(fmt.Errorf("%s.ranks must contain at least one rank", prefix)) {
				return false
			}
		}
		if container.UnityCatalogImage != "" || !unavailable[prefix+".unity_catalog_image"] {
			if !unityCatalogImageRe().MatchString(container.UnityCatalogImage) && !report(fmt.Errorf("%s.unity_catalog_image must be in the format '<catalog>.<schema>.<image>:<tag>', got %q", prefix, container.UnityCatalogImage)) {
				return false
			}
		}
		if container.EnvironmentVariables != nil {
			if len(container.EnvironmentVariables.Files) > 0 && !report(fmt.Errorf("%s.environment_variables.files is not supported while container environment variables use workspace sidecars; use environment_variables.variables", prefix)) {
				return false
			}
			for _, name := range slices.Sorted(maps.Keys(container.EnvironmentVariables.Variables)) {
				value := container.EnvironmentVariables.Variables[name]
				if strings.HasPrefix(value, "{{secrets/") && !secretTemplateRe().MatchString(value) && !report(fmt.Errorf("%s.environment_variables.variables.%s has an invalid secret reference %q; expected {{secrets/<scope>/<key>}}", prefix, name, value)) {
					return false
				}
			}
		}
		for _, rank := range container.Ranks {
			switch owner, exists := owners[rank]; {
			case nodeCount > 0 && (rank < 0 || rank >= nodeCount):
				ranksValid = false
				if !report(fmt.Errorf("%s.ranks contains %d, but valid ranks for this compute are 0 through %d", prefix, rank, nodeCount-1)) {
					return false
				}
			case rank < 0:
				if !report(fmt.Errorf("%s.ranks contains %d, but ranks must be nonnegative", prefix, rank)) {
					return false
				}
			case exists:
				ranksValid = false
				if !report(fmt.Errorf("rank %d is assigned to both containers %q and %q", rank, owner, container.Name)) {
					return false
				}
			default:
				owners[rank] = container.Name
			}
		}
	}
	if ranksValid && len(owners) < nodeCount {
		for rank := range nodeCount {
			if _, exists := owners[rank]; !exists {
				return report(fmt.Errorf("rank %d is not assigned to a container; containers.ranks must partition ranks 0 through %d exactly once", rank, nodeCount-1))
			}
		}
	}
	return true
}

// validateExperimentName enforces the Databricks Jobs API task_key constraints:
// the experiment_name becomes a task key, which caps at 100 characters and allows
// only alphanumerics, hyphens, and underscores.
func validateExperimentName(v string) error {
	if v == "" {
		return errors.New("experiment_name cannot be empty")
	}
	if len(v) > 100 {
		return fmt.Errorf("experiment_name must be 100 characters or less (got %d); this is the Jobs API task_key length limit", len(v))
	}
	if !taskKeyRe().MatchString(v) {
		return fmt.Errorf("invalid experiment_name %q: only alphanumeric characters, hyphens (-), and underscores (_) are allowed", v)
	}
	return nil
}

// validateCommand enforces command is non-empty and within the line-count cap.
func validateCommand(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("command cannot be empty")
	}
	lineCount := strings.Count(v, "\n") + 1
	if lineCount > 1000 {
		return fmt.Errorf("command is too long (%d lines); maximum is 1000 lines — move complex logic into a script in your code_source", lineCount)
	}
	return nil
}

// checkSecretRefs checks that secret references use the "scope/key" format.
func checkSecretRefs(secrets map[string]string, report func(error) bool) bool {
	for _, varName := range slices.Sorted(maps.Keys(secrets)) {
		ref := secrets[varName]
		parts := strings.Split(ref, "/")
		switch {
		case len(parts) != 2:
			if !report(fmt.Errorf("invalid secret reference %q for variable %q: expected format 'scope/key' (e.g., my_scope/hf_token)", ref, varName)) {
				return false
			}
		case parts[0] == "" || parts[1] == "":
			if !report(fmt.Errorf("invalid secret reference %q for variable %q: scope and key cannot be empty", ref, varName)) {
				return false
			}
		}
	}
	return true
}

// environmentConfig is the `environment` block: dependencies and runtime image
// settings.
type environmentConfig struct {
	Dependencies      dependencies `yaml:"dependencies" help:"Inline list of packages to install. Not allowed alongside unity_catalog_image." docs:"/machine-learning/ai-runtime/connecting/cli/yaml-config#environment"`
	Version           stringOrInt  `yaml:"version" help:"Managed environment to start from, e.g. 6 for the Standard environment or databricks_ai_v6 for the Databricks AI environment (default: 6). Standard includes CUDA but, from version 5, not PyTorch; add it with dependencies. The Databricks AI environment adds PyTorch, Transformers, and other ML libraries. See Docs below for supported versions and release notes.\n\n  Preinstalled packages (version 6; for another version, change 6 in the URL):\n    Databricks AI: https://docs.databricks.com/aws/en/documents/requirements-ai-gpu-6.txt\n    Standard:      https://docs.databricks.com/aws/en/documents/requirements-env-gpu-6.txt" docs:"/machine-learning/ai-runtime/develop-workloads/environment"`
	UnityCatalogImage string       `yaml:"unity_catalog_image" help:"Unity Catalog custom image to run the workload on, as <catalog>.<schema>.<image>:<tag>. Not allowed alongside dependencies or version."`
}

func (e *environmentConfig) validate() error {
	unityCatalogImage := e.UnityCatalogImage
	if unityCatalogImage != "" && !unityCatalogImageRe().MatchString(unityCatalogImage) {
		return fmt.Errorf("environment.unity_catalog_image must be in the format '<catalog>.<schema>.<image>:<tag>', got %q", e.UnityCatalogImage)
	}

	// unity_catalog_image is exclusive with dependencies/version: the image already
	// pins the full runtime.
	if unityCatalogImage != "" {
		var conflicting []string
		if e.Dependencies.set {
			conflicting = append(conflicting, "dependencies")
		}
		if e.Version.set {
			conflicting = append(conflicting, "version")
		}
		if len(conflicting) > 0 {
			return fmt.Errorf("when 'unity_catalog_image' is specified under 'environment', these fields are not allowed: %s", strings.Join(conflicting, ", "))
		}
		return nil
	}

	if e.Version.set {
		version, err := validateRuntimeVersion(e.Version.raw, "environment.version")
		if err != nil {
			return err
		}
		e.Version.raw = version
	}

	return nil
}

// dependencies is environment.dependencies: an inline list of packages. A scalar
// (e.g. a path to a requirements file) is rejected — the list may itself reference
// a requirements.txt, but dependencies must be given as a list.
type dependencies struct {
	set  bool
	list []string
}

func (d *dependencies) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return errors.New("environment.dependencies must be a list of packages or reference a requirements.txt. A direct file reference is not supported. See: databricks air run -h config.environment.dependencies")
	}
	d.set = true
	return node.Decode(&d.list)
}

// stringOrInt holds a scalar that may be a string or an integer in YAML
// (environment.version). The raw text is kept; integer-format validation is a
// launch-time concern.
type stringOrInt struct {
	set bool
	raw string
}

func (s *stringOrInt) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return errors.New("environment.version must be a string or integer")
	}
	s.set = true
	s.raw = node.Value
	return nil
}

// codeSourceConfig is the `code_source` block. Only the "snapshot" type exists.
type codeSourceConfig struct {
	Type           *string               `yaml:"type,omitempty" hidden:"yes"`
	Snapshot       *snapshotSourceConfig `yaml:",inline"`
	LegacySnapshot *snapshotSourceConfig `yaml:"snapshot,omitempty" hidden:"yes"`
}

func (c *codeSourceConfig) validate(unavailable map[string]bool) error {
	if c.Type != nil && strings.TrimSpace(*c.Type) == "" {
		return errors.New("code_source.type cannot be empty; omit it to use snapshot")
	}
	if c.Type != nil && *c.Type != "snapshot" {
		return fmt.Errorf("code_source.type must be 'snapshot', got %q", *c.Type)
	}
	if c.Snapshot != nil && c.LegacySnapshot != nil {
		return errors.New("code_source cannot combine the nested 'snapshot' block with direct fields; remove the 'snapshot' wrapper and place all fields directly under code_source")
	}

	snapshot := c.Snapshot
	prefix := "code_source"
	if snapshot == nil {
		snapshot = c.LegacySnapshot
		prefix = "code_source.snapshot"
	}
	if snapshot == nil {
		if unavailable["code_source.root_path"] {
			return nil
		}
		return errors.New("code_source requires snapshot configuration with root_path")
	}
	if err := snapshot.validate(prefix, unavailable[prefix+".root_path"]); err != nil {
		return err
	}

	c.Snapshot = snapshot
	c.LegacySnapshot = nil
	return nil
}

// snapshotSourceConfig describes a local directory to tar and upload.
type snapshotSourceConfig struct {
	RootPath     string   `yaml:"root_path" help:"Code directory to archive, with relative paths resolved from the workload YAML's directory. A git-pinned subdirectory packages only that subtree." required:"when code_source is set"`
	RemoteVolume *string  `yaml:"remote_volume" help:"Volume to upload the archive to. Must start with /Volumes/."`
	Git          *gitRef  `yaml:"git" help:"Pin the snapshot to a specific git revision."`
	IncludePaths []string `yaml:"include_paths" help:"Restrict the archive to these paths, relative to root_path and without \"..\". Omit to include everything."`
}

func (s *snapshotSourceConfig) validate(prefix string, missingRootReported bool) error {
	if strings.TrimSpace(s.RootPath) == "" && !missingRootReported {
		return fmt.Errorf("%s.root_path cannot be empty", prefix)
	}

	if s.RemoteVolume != nil && !strings.HasPrefix(*s.RemoteVolume, "/Volumes/") {
		return fmt.Errorf("%s.remote_volume must start with '/Volumes/'", prefix)
	}

	// A non-nil but empty include_paths is an explicit mistake (omit it instead).
	if s.IncludePaths != nil && len(s.IncludePaths) == 0 {
		return fmt.Errorf("%s.include_paths cannot be an empty list; either omit it or provide paths", prefix)
	}
	for _, p := range s.IncludePaths {
		p = strings.TrimSpace(p)
		if p == "" {
			return fmt.Errorf("%s.include_paths entry cannot be empty", prefix)
		}
		if strings.HasPrefix(p, "/") {
			return fmt.Errorf("%s.include_paths must be relative paths, got: %s", prefix, p)
		}
		// No parent traversal: snapshots must stay within root_path.
		if slices.Contains(strings.Split(p, "/"), "..") {
			return fmt.Errorf("%s.include_paths cannot contain '..' traversal, got: %s", prefix, p)
		}
	}

	if s.Git != nil {
		return s.Git.validate()
	}
	return nil
}

// gitRef pins a snapshot to a specific git ref. branch and commit are mutually
// exclusive; remote is only meaningful with branch.
type gitRef struct {
	Branch *string   `yaml:"branch" help:"Branch to pin to, resolved to its local HEAD. Mutually exclusive with commit." required:"one of branch or commit"`
	Commit *string   `yaml:"commit" help:"Commit to pin to. Mutually exclusive with branch." required:"one of branch or commit"`
	Remote gitRemote `yaml:"remote" help:"No longer supported: the snapshot archives your local copy. Only false is accepted; use commit to pin a revision."`
}

func (g *gitRef) validate() error {
	if g.Branch != nil && !gitRefRe().MatchString(*g.Branch) {
		return fmt.Errorf("invalid git.branch format %q: only alphanumeric characters, hyphens, dots, slashes, and underscores are allowed", *g.Branch)
	}

	// The remote-fetch path (fetching a branch's remote HEAD) is deprecated: the
	// snapshot archives the local copy only. A truthy git.remote (a name or `true`)
	// is rejected; `remote: false` is the default (local HEAD) and stays valid.
	if g.Remote.truthy() {
		return errors.New("git.remote is no longer supported: the snapshot archives your local copy, so a branch resolves to its local HEAD. To deploy a specific committed revision, use git.commit")
	}

	if g.Branch == nil && g.Commit == nil {
		return errors.New("git: must specify either 'branch' or 'commit'")
	}
	if g.Branch != nil && g.Commit != nil {
		return errors.New("git: 'branch' and 'commit' are mutually exclusive — specify only one")
	}
	return nil
}

// gitRemote is git.remote: false (default, use local HEAD), true (auto-detect the
// remote), or a remote name string.
type gitRemote struct {
	set      bool
	isString bool
	name     string
	enabled  bool
}

func (r *gitRemote) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return errors.New("git.remote must be a boolean or a remote name string")
	}
	r.set = true
	if node.Tag == "!!bool" {
		return node.Decode(&r.enabled)
	}
	r.isString = true
	r.name = node.Value
	return nil
}

// truthy reports whether remote requests a remote fetch (mirrors Python's
// truthiness of the bool|str union).
func (r *gitRemote) truthy() bool {
	if r.isString {
		return r.name != ""
	}
	return r.enabled
}

// permission is a DABs-compatible permission grant: exactly one principal plus a
// level.
type permission struct {
	UserName             *string `yaml:"user_name" help:"Grant to this user, by email. Exactly one principal field per grant." required:"one principal per grant"`
	GroupName            *string `yaml:"group_name" help:"Grant to this group, by name. Exactly one principal field per grant." required:"one principal per grant"`
	ServicePrincipalName *string `yaml:"service_principal_name" help:"Grant to this service principal, by name. Exactly one principal field per grant." required:"one principal per grant"`
	// Level is a databricks PermissionLevel (e.g. CAN_VIEW, CAN_MANAGE). Enum
	// membership is validated server-side; here we only require it to be set.
	Level string `yaml:"level" help:"Permission level to grant, e.g. CAN_VIEW or CAN_MANAGE. Validated server-side." required:"when a grant is listed"`
}

func (p *permission) validate() error {
	principals := map[string]*string{
		"user_name":              p.UserName,
		"group_name":             p.GroupName,
		"service_principal_name": p.ServicePrincipalName,
	}
	var set []string
	for name, val := range principals {
		if val != nil {
			set = append(set, name)
		}
	}
	switch len(set) {
	case 0:
		return errors.New("permissions: one of 'user_name', 'group_name', or 'service_principal_name' must be specified")
	case 1:
		name := set[0]
		if strings.TrimSpace(*principals[name]) == "" {
			return fmt.Errorf("permissions: '%s' cannot be empty", name)
		}
	default:
		return errors.New("permissions: only one of 'user_name', 'group_name', or 'service_principal_name' can be specified")
	}

	if strings.TrimSpace(p.Level) == "" {
		return errors.New("permissions: 'level' is required")
	}
	return nil
}

// Below: `air run -h config.<field>`, which documents the schema above from its
// yaml/help/required struct tags.

// configHelpRoot is the optional leading segment of a help path (`config.compute`
// or bare `compute`).
const configHelpRoot = "config"

// runCommandPath is the command whose -h documents runConfig.
const runCommandPath = "databricks air run"

// writeConfigFieldHelp resolves a dotted config path and writes its docs.
func writeConfigFieldHelp(w io.Writer, path string) error {
	field, err := resolveConfigField(path)
	if err != nil {
		return err
	}
	renderConfigField(w, runCommandPath, field, nil, true)
	return nil
}

// freeFormConfigFields hold free-form maps, so path resolution stops at them:
// their keys are chosen by the user, not the schema.
var freeFormConfigFields = map[string]bool{
	"parameters":    true,
	"env_variables": true,
	"secrets":       true,
}

// configTypeNames labels the polymorphic unions, whose YAML shape reflection
// can't see (unexported fields filled by a custom UnmarshalYAML).
var configTypeNames = map[reflect.Type]string{
	reflect.TypeFor[dependencies](): "list of strings",
	reflect.TypeFor[stringOrInt]():  "string or int",
	reflect.TypeFor[gitRemote]():    "bool or string",
}

// configField is one resolved node of the run config schema.
type configField struct {
	path     string
	typeName string
	// goType is the field's Go type, which decides what its YAML value may be.
	goType   reflect.Type
	required string
	help     string
	// group is the help heading the field is listed under; empty means "Fields".
	group string
	// docs is a docs page path shared by every cloud; see configDocsBases.
	docs   string
	hidden bool
	// freeForm marks a user-keyed map (parameters/secrets/env_variables): no
	// children, yet any sub-path into it is valid.
	freeForm bool
	// shell marks a shell command, which an --override keeps as written.
	shell    bool
	children []configField // nil for a leaf
}

// configSchema is the single reflection walk over runConfig; both
// `-h config.<field>` and --override path validation resolve against it.
func configSchema() configField {
	return configField{
		path: configHelpRoot,
		help: `Workload YAML schema. For a field's full description and any documented constraints, pass its path to -h as shown below.

    databricks air run -h config.compute.accelerator_type

  Minimal example:
    experiment_name: my-run
    compute:
      num_accelerators: 1
      accelerator_type: GPU_1xA10
    code_source:
      root_path: .
    command: python "$CODE_SOURCE_PATH/train.py"`,
		children: describeStruct(reflect.TypeFor[runConfig](), configHelpRoot),
	}
}

// resolveConfigField resolves a dotted YAML path against the run config schema.
// The leading "config." is optional; an empty path describes the whole schema.
func resolveConfigField(path string) (configField, error) {
	return resolveSchemaField(configSchema(), path)
}

// schemaHelp is the help of a command whose YAML schema documents a field given as
// a positional argument to -h, as in `-h config.compute`. cobra passes -h's
// positional args to the help func before Args/required-flag validation, so a
// field is documented without needing -f. agentSkill adds the agent skill note to
// `air run -h config`, and computeOptions, when set, loads the workspace's compute
// options a field's help lists. The help ends with the skill hint, as a command's
// own help does.
func schemaHelp(schema func() configField, commandPath string, agentSkill bool, computeOptions func(c *cobra.Command, args []string, field configField) []computeOption) func(*cobra.Command, []string) {
	return func(c *cobra.Command, args []string) {
		fields := c.Flags().Args()
		if len(fields) == 0 {
			// Parent() is nil for a detached command (unit tests).
			if parent := c.Parent(); parent != nil {
				parent.HelpFunc()(c, args)
				return
			}
			_ = c.Usage()
			return
		}
		field, err := resolveSchemaField(schema(), fields[0])
		if err != nil {
			c.PrintErrln("Error:", err)
			return
		}
		var options []computeOption
		if computeOptions != nil {
			options = computeOptions(c, args, field)
		}
		hint := root.NewSkillsHelpHint(c)
		hint.WriteStderr(c)
		renderConfigField(c.OutOrStdout(), commandPath, field, options, agentSkill)
		hint.WriteFooter(c)
	}
}

// resolveSchemaField resolves a dotted YAML path against a config schema rooted
// at root, as resolveConfigField does for the run config.
func resolveSchemaField(root configField, path string) (configField, error) {
	trimmed := strings.TrimPrefix(strings.TrimPrefix(path, configHelpRoot), ".")
	if trimmed == "" {
		return root, nil
	}

	current := root
	for i, part := range strings.Split(trimmed, ".") {
		if current.freeForm {
			// Keys are user-defined, so the map is the most specific node.
			return configField{}, fmt.Errorf("%q holds user-defined keys, so %q is not part of the schema; see %q instead", current.path, part, current.path)
		}
		if len(current.children) == 0 {
			return configField{}, fmt.Errorf("%q is not an object, so it has no field %q", current.path, part)
		}
		child, ok := findConfigChild(current.children, part)
		if !ok || child.hidden {
			return configField{}, unknownConfigFieldError(current, part, strings.Split(trimmed, ".")[:i+1])
		}
		current = child
	}
	return current, nil
}

// findConfigChild looks up an immediate child by its YAML name.
func findConfigChild(children []configField, name string) (configField, bool) {
	for _, c := range children {
		if configLeafName(c.path) == name {
			return c, true
		}
	}
	return configField{}, false
}

// configLeafName returns the last segment of a dotted path.
func configLeafName(path string) string {
	_, leaf, found := cutLast(path, ".")
	if !found {
		return path
	}
	return leaf
}

// cutLast splits s around the final instance of sep.
func cutLast(s, sep string) (before, after string, found bool) {
	before, after, ok := strings.CutLast(s, sep)
	if !ok {
		return s, "", false
	}
	return before, after, true
}

// unknownConfigFieldError reports an unresolvable segment, naming the valid
// siblings and, when one is close enough, a suggestion.
func unknownConfigFieldError(parent configField, part string, matched []string) error {
	names := visibleConfigChildNames(parent)

	msg := fmt.Sprintf("unknown config field %q", configHelpRoot+"."+strings.Join(matched, "."))
	if suggestion, ok := closestConfigField(part, names); ok {
		msg += fmt.Sprintf("; did you mean %q?", suggestion)
	}
	return fmt.Errorf("%s\n\nfields under %q are: %s", msg, parent.path, strings.Join(names, ", "))
}

// visibleConfigChildNames returns the sorted YAML names of a field's documented
// children.
func visibleConfigChildNames(parent configField) []string {
	names := make([]string, 0, len(parent.children))
	for _, c := range parent.children {
		if c.hidden {
			continue
		}
		names = append(names, configLeafName(c.path))
	}
	slices.Sort(names)
	return names
}

// closestConfigField suggests a renamed field or the nearest candidate by edit
// distance, if one is close enough to be worth suggesting.
func closestConfigField(name string, candidates []string) (string, bool) {
	// The renamed pool selector is too distant for the typo heuristic.
	if name == "pool_id" && slices.Contains(candidates, "accelerator_pool_id") {
		return "accelerator_pool_id", true
	}
	best, bestDist := "", 0
	for _, c := range candidates {
		d := configEditDistance(name, c)
		// Allow roughly a third of the name to differ, and always accept a
		// single edit so short names still get a suggestion.
		limit := max(len(c)/3, 1)
		if d <= limit && (best == "" || d < bestDist) {
			best, bestDist = c, d
		}
	}
	return best, best != ""
}

// configEditDistance computes the Levenshtein distance between two strings.
func configEditDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(min(curr[j-1]+1, prev[j]+1), prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

// describeStruct reads a struct's yaml/help/required tags into configFields,
// recursing into nested objects. Declaration order matches validate()'s errors.
func describeStruct(t reflect.Type, prefix string) []configField {
	var out []configField
	for f := range t.Fields() {
		tag := f.Tag.Get("yaml")
		if tag == "" || tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if slices.Contains(strings.Split(options, ","), "inline") {
			if nested := underlyingConfigStruct(f.Type); nested != nil {
				out = append(out, describeStruct(nested, prefix)...)
			}
			continue
		}
		if name == "" || name == "-" {
			continue
		}

		field := configField{
			path:     prefix + "." + name,
			typeName: configTypeName(f.Type),
			goType:   f.Type,
			required: f.Tag.Get("required"),
			help:     f.Tag.Get("help"),
			group:    f.Tag.Get("group"),
			docs:     f.Tag.Get("docs"),
			hidden:   f.Tag.Get("hidden") == "yes",
			freeForm: freeFormConfigFields[name],
			shell:    f.Tag.Get("shell") == "yes",
		}
		if nested := underlyingConfigStruct(f.Type); nested != nil && !field.freeForm {
			field.children = describeStruct(nested, field.path)
		}
		out = append(out, field)
	}
	return out
}

// configTypeName renders a field's YAML-facing type.
func configTypeName(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if name, ok := configTypeNames[t]; ok {
		return name
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Int:
		return "int"
	case reflect.Bool:
		return "bool"
	case reflect.Slice:
		return "list of " + configTypeName(t.Elem())
	case reflect.Map:
		return fmt.Sprintf("map of %s to %s", configTypeName(t.Key()), configTypeName(t.Elem()))
	case reflect.Struct:
		return "object"
	case reflect.Interface:
		return "any"
	default:
		return t.Kind().String()
	}
}

// underlyingConfigStruct unwraps pointer/slice indirection and returns the struct
// type a field decodes into, or nil if it is not a struct. The polymorphic unions
// are excluded: they are structs, but their YAML shape is scalar or list.
func underlyingConfigStruct(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if _, ok := configTypeNames[t]; ok {
		return nil
	}
	if t.Kind() == reflect.Struct {
		return t
	}
	return nil
}

func fieldUsesComputeOptions(path string) bool {
	return path == "config.compute" || path == "config.compute.accelerator_type" || path == "config.compute.num_accelerators"
}

// renderConfigField writes a resolved field's documentation. An object lists its
// immediate children; a leaf gets its type, required-ness, and description.
// command is the command whose -h documents the schema; agentSkill adds the agent
// skill note to `air run -h config`.
func renderConfigField(w io.Writer, command string, f configField, computeOptions []computeOption, agentSkill bool) {
	fmt.Fprintf(w, "%s\n", f.path)
	if f.help != "" {
		fmt.Fprintf(w, "  %s\n", f.help)
	}
	showDocs := true
	if fieldUsesComputeOptions(f.path) && computeOptions != nil {
		showDocs = len(computeOptions) == 0
		heading := "Supported accelerator types in this workspace:"
		if f.path == "config.compute.num_accelerators" {
			heading = "Supported num_accelerators by accelerator type in this workspace:"
		}
		fmt.Fprintf(w, "\n  %s\n", heading)
		if len(computeOptions) == 0 {
			fmt.Fprintln(w, "    No accelerator types are supported for AI Runtime in this workspace.")
		}
		for _, option := range computeOptions {
			description := formatPerNodeAcceleratorCount(option)
			if f.path == "config.compute.num_accelerators" {
				var needsDocs bool
				description, needsDocs = formatSupportedAcceleratorCounts(option)
				showDocs = showDocs || needsDocs
			}
			// The accelerator type is the workspace's text.
			fmt.Fprintf(w, "    %s - %s%s\n", textutil.EscapeControlOneLine(option.HardwareAccelerator), description, launchStageBadge(option.LaunchStage))
		}
	}

	if showDocs && f.docs != "" {
		page, fragment, hasFragment := strings.Cut(f.docs, "#")
		if hasFragment {
			fragment = "#" + fragment
		}
		fmt.Fprintln(w, "\n  Docs:")
		for _, d := range configDocsBases {
			fmt.Fprintf(w, "    %-6s %s%s%s%s\n", d.cloud+":", d.base, page, d.markdownSuffix, fragment)
		}
	}

	if len(f.children) == 0 {
		fmt.Fprintf(w, "\n  Type:     %s\n", f.typeName)
		required := f.required
		if required == "" {
			required = "no"
		}
		fmt.Fprintf(w, "  Required: %s\n", required)
		return
	}

	width := 0
	for _, c := range f.children {
		if c.hidden {
			continue
		}
		width = max(width, len(configLeafName(c.path)))
	}
	for _, group := range configFieldGroups(f.children) {
		title := "Fields"
		if group != "" {
			title = group
		}
		fmt.Fprintf(w, "\n  %s:\n", title)
		for _, c := range groupFieldsRequiredFirst(f.children, group) {
			fmt.Fprintf(w, "    %-*s  %s\n", width, configLeafName(c.path), configFieldSummary(c))
		}
	}
	fmt.Fprintf(w, "\nFor details on a field, run \"%s -h %s.<field>\".\n", command, f.path)
	// The runtime and skill notes are about run YAML, so only `air run -h config` shows them.
	if f.path == configHelpRoot && command == runCommandPath {
		fmt.Fprint(w, runtimeEnvHelp)
		if agentSkill {
			fmt.Fprint(w, agentSkillHelp)
		}
	}
}

// skillInstallCommand installs the databricks-ai-runtime agent skill. Help
// pages that point coding agents at the skill share it.
const skillInstallCommand = "databricks aitools install --skills-only --skills databricks-ai-runtime"

// runtimeEnvHelp follows the fields in `-h config`: training code needs these
// variables (MLFLOW_RUN_ID especially, since the runtime has already created the
// MLflow run), and the YAML schema is where people and agents look for them.
const runtimeEnvHelp = `
Environment variables for the command on each node:
  CODE_SOURCE_PATH              Extracted code_source directory
  MLFLOW_RUN_ID                 MLflow run created for this attempt; log metrics and artifacts to it.
                                mlflow.start_run() removes it from the environment, so read it
                                first or use mlflow.active_run().info.run_id afterwards
  NUM_NODES, NODE_RANK          Node count and this node's rank (0 to NUM_NODES-1)
  WORLD_SIZE, LOCAL_WORLD_SIZE  GPUs across all nodes, and on this node
  MASTER_ADDR, MASTER_PORT      Rank-0 address for distributed launchers such as torchrun
  HYPERPARAMETERS_PATH          The parameters YAML, when parameters is set

Use the node variables to configure torchrun. It assigns each worker a global RANK
and a LOCAL_RANK within its node. To avoid the PyTorch error
"Default process group has not been initialized", call torch.distributed.init_process_group()
in each participating worker before a default-group collective such as
torch.distributed.barrier(), unless your framework has already initialized the group.
Single-process inference that uses no distributed operations needs no process group.
`

// agentSkillHelp closes `-h config`: users look up the schema while writing
// YAML, which is when an agent skill that writes it for them is most useful.
const agentSkillHelp = `
Let a coding agent write this YAML for you with the databricks-ai-runtime skill:
  ` + skillInstallCommand + `
  (add --scope project to install into the current project)
  https://github.com/databricks/databricks-agent-skills/tree/main/skills/databricks-ai-runtime
`

// configDocsBases are the per-cloud docs roots and Markdown selectors. GCP has
// no separate AI Runtime docs, so AWS covers it.
var configDocsBases = []struct{ cloud, base, markdownSuffix string }{
	{"AWS", "https://docs.databricks.com/aws/en", ".md"},
	{"Azure", "https://learn.microsoft.com/azure/databricks", "?accept=text/markdown"},
}

// configFieldGroupOrder lists help headings from most to least commonly needed.
// Ungrouped fields come first; unlisted groups follow in declaration order.
var configFieldGroupOrder = []string{"", "Workload", "Execution", "MLflow tracking", "Access and cost attribution", "GPU Pools (optional)"}

// groupFieldsRequiredFirst returns the visible fields under one heading, with
// required fields first so a reader sees what every config must set.
// Otherwise declaration order is kept.
func groupFieldsRequiredFirst(fields []configField, group string) []configField {
	var out []configField
	for _, c := range fields {
		if !c.hidden && c.group == group {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b configField) int {
		return cmp.Compare(requiredRank(a), requiredRank(b))
	})
	return out
}

func requiredRank(f configField) int {
	if requiredMarker(f) != "" {
		return 0
	}
	return 1
}

// requiredMarker labels a field that must be set, either always or under a
// stated condition ("when ..."/"unless ..."). Other required tags describe a
// choice between sibling fields and are explained in the field's own help.
func requiredMarker(f configField) string {
	switch {
	case f.required == "yes":
		return "(required)"
	case strings.HasPrefix(f.required, "when "), strings.HasPrefix(f.required, "unless "):
		return "(required " + f.required + ")"
	}
	return ""
}

// configFieldGroups returns the headings used by the visible fields, in display order.
func configFieldGroups(fields []configField) []string {
	var used []string
	for _, c := range fields {
		if !c.hidden && !slices.Contains(used, c.group) {
			used = append(used, c.group)
		}
	}
	var out []string
	for _, g := range configFieldGroupOrder {
		if slices.Contains(used, g) {
			out = append(out, g)
		}
	}
	for _, g := range used {
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}

func formatPerNodeAcceleratorCount(option computeOption) string {
	count := option.PerNodeAcceleratorCount
	if count == nil {
		acceleratorType, err := parseGPUType(option.HardwareAccelerator)
		if err == nil {
			if fallback, err := gpusPerNode(acceleratorType); err == nil {
				count = &fallback
			}
		}
	}
	if count == nil {
		return "accelerator count per node unavailable"
	}
	unit := "accelerators"
	if *count == 1 {
		unit = "accelerator"
	}
	return fmt.Sprintf("%d %s per node", *count, unit)
}

func formatSupportedAcceleratorCounts(option computeOption) (description string, needsDocs bool) {
	if option.PerNodeAcceleratorCount == nil || *option.PerNodeAcceleratorCount <= 0 || option.MultiNodeSupported == nil {
		return "see Docs below", true
	}
	count := int64(*option.PerNodeAcceleratorCount)
	if !*option.MultiNodeSupported {
		return strconv.FormatInt(count, 10), false
	}
	if count == 1 {
		return "positive integers (1, 2, 3, ...)", false
	}
	return fmt.Sprintf("multiples of %d (%d, %d, %d, ...)", count, count, 2*count, 3*count), false
}

func launchStageBadge(stage string) string {
	labels := map[string]string{
		"PRIVATE_PREVIEW": "Private Preview",
		"PUBLIC_BETA":     "Beta",
		"PUBLIC_PREVIEW":  "Public Preview",
	}
	if label := labels[stage]; label != "" {
		return " [" + label + "]"
	}
	return ""
}

// configFieldSummary is the one-line description used in a field listing: the
// first sentence of the help text, annotated when the field is required.
func configFieldSummary(f configField) string {
	summary := firstSentence(f.help)
	if marker := requiredMarker(f); marker != "" {
		summary = marker + " " + summary
	}
	return summary
}

// sentenceAbbreviations end in a period that does not close a sentence, so
// firstSentence must not break on them.
var sentenceAbbreviations = []string{"e.g.", "i.e.", "etc.", "vs.", "cf."}

// firstSentence returns s up to and including the first sentence-ending period,
// i.e. the first ". " boundary not immediately preceded by a known abbreviation.
// Returns s unchanged when it holds a single sentence.
func firstSentence(s string) string {
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '.' || s[i+1] != ' ' {
			continue
		}
		candidate := s[:i+1]
		if slices.ContainsFunc(sentenceAbbreviations, func(a string) bool {
			return strings.HasSuffix(candidate, a)
		}) {
			continue
		}
		return candidate
	}
	return s
}
