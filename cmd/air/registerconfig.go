package aircmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"
)

// This file defines the `air models register` YAML schema and its validation. A
// logged model is served as it was logged. For a checkpoint, engine selects what
// serves it: the user's command when it's set, dedicated inference when it isn't.
// The server validates what needs the workspace, such as task names, runtimes and
// dependencies.

// registerCommandPath is the command whose -h documents registerConfig.
const registerCommandPath = "databricks air models register"

// What serves a registered checkpoint.
const (
	// variantCommand: the command in engine.
	variantCommand = "command"
	// variantDedicated: Databricks, with dedicated inference.
	variantDedicated = "dedicated"
	// variantLoggedModel: a logged model, as its own MLmodel says.
	variantLoggedModel = "logged_model"
)

// Prefixes of model_source: a volume directory holding a checkpoint, or a logged
// model, named as MLflow names it.
const (
	volumeSourcePrefix      = "/Volumes/"
	loggedModelSourcePrefix = "models:/"
)

// Limits the server enforces on a registration, checked here to fail early.
const (
	maxServingCommandChars = 32 * 1024
	maxVolumePathChars     = 1024
	maxDependencies        = 1000
)

// volumeDirectoryRe matches a volume, or a path in one: the names of the volume's
// catalog and schema and its own, which hold no space, control character, ".", "/"
// or backtick. An empty part, a blank one and "." or ".." are no names.
var volumeDirectoryRe = sync.OnceValue(func() *regexp.Regexp {
	const name = "[^\\s\\x00-\\x1f\\x7f./`]+"
	return regexp.MustCompile("^/Volumes/" + name + "/" + name + "/" + name + "(/|$)")
})

// registrationKeyRe matches the registration keys the server records.
var registrationKeyRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`) })

// loggedModelSourceRe matches a logged model named by its ID, as the server accepts
// it; models:/<name>/<version> names a version instead.
var loggedModelSourceRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^models:/m-[0-9a-f]{1,64}$`) })

// registerConfig is the `air models register` YAML schema: a checkpoint or logged model
// to register as a new version of a Unity Catalog model.
type registerConfig struct {
	ModelSource string                `yaml:"model_source" help:"Unity Catalog volume directory holding a checkpoint's weights, as /Volumes/<catalog>/<schema>/<volume>/<path>, or a logged model, as models:/m-<id>. Model Serving copies the directory, with its subdirectories, or the logged model's files as they were logged, into the new version." required:"yes"`
	UCModel     string                `yaml:"uc_model" help:"Unity Catalog model, as <catalog>.<schema>.<model>. The checkpoint or logged model is registered as a new version of it, creating the model if it doesn't exist." required:"yes"`
	Engine      *registerEngineConfig `yaml:"engine" help:"Your own model server for a checkpoint: the command that starts it and the serverless environment it runs on. Without engine, Databricks serves the checkpoint with dedicated inference. A logged model is served as it was logged, so it takes no engine."`
}

// registerEngineConfig is the `engine` block: the model server of a checkpoint.
type registerEngineConfig struct {
	Environment *registerEnvironmentConfig `yaml:"environment" help:"Serverless environment to serve the command on, and the packages to install. The model uses its Python version." required:"yes"`
	Command     *string                    `yaml:"command" shell:"yes" help:"Shell command that starts a model server over the checkpoint's weights on port 8080, at most 32,768 characters. It runs from the directory where the checkpoint appears under its own name." required:"yes"`
	Task        *string                    `yaml:"task" help:"The task Model Serving routes to the command: llm/v1/chat (the default), or another such as llm/v1/embeddings or llm/v1/audio/transcriptions."`
}

// registerEnvironmentConfig is the `engine.environment` block.
type registerEnvironmentConfig struct {
	Version      *stringOrInt `yaml:"version" required:"yes" help:"Serverless environment version, as for air run: 6, or databricks_ai_v6 for the Databricks AI environment. The Databricks AI environment adds PyTorch, Transformers and vLLM to the Standard environment, which includes CUDA, and needs GPU compute. With databricks_ai_v6 the command always runs on the Databricks AI environment. With 6 it also does, unless dependencies install SGLang: then it runs on the Standard environment."`
	Dependencies []string     `yaml:"dependencies" help:"pip requirement lines to install, e.g. einops==0.8.0, at most 1,000."`
}

// variant is what serves the model: a logged model's own MLmodel, a checkpoint's
// command when engine is set, else dedicated inference.
func (c *registerConfig) variant() string {
	if c.isLoggedModel() {
		return variantLoggedModel
	}
	if c.Engine != nil {
		return variantCommand
	}
	return variantDedicated
}

// validate checks the whole config, returning the first failure. Fields are checked
// in declaration order to keep errors stable.
func (c *registerConfig) validate() error {
	if err := validateModelSource("model_source", c.ModelSource); err != nil {
		return err
	}
	if err := validateUCModelName(c.UCModel, "uc_model", ""); err != nil {
		return err
	}
	if c.Engine == nil {
		return nil
	}
	// The logged model's MLmodel already says how it is served.
	if c.isLoggedModel() {
		return errors.New("a logged model is served as it was logged, with its own environment: remove engine")
	}
	return c.Engine.validate()
}

// isLoggedModel reports whether model_source names a logged model rather than a
// checkpoint in a volume.
func (c *registerConfig) isLoggedModel() bool {
	return strings.HasPrefix(c.ModelSource, loggedModelSourcePrefix)
}

// validate checks the engine of a checkpoint served by command.
func (e *registerEngineConfig) validate() error {
	if e.Command == nil {
		return errors.New("engine.command is required: the shell command that starts your model server on port 8080")
	}
	if strings.TrimSpace(*e.Command) == "" {
		return errors.New("engine.command cannot be empty")
	}
	if n := serverLength(*e.Command); n > maxServingCommandChars {
		return fmt.Errorf("engine.command must be at most %d characters, got %d", maxServingCommandChars, n)
	}
	if e.Task != nil && strings.TrimSpace(*e.Task) == "" {
		return errors.New("engine.task cannot be empty; leave it out to serve llm/v1/chat")
	}
	if e.Environment == nil {
		return errors.New("engine.environment is required: the serverless environment and packages to serve the command on")
	}
	return e.Environment.validate()
}

// validateModelSource checks the model source named by field: a logged model by its
// ID, or else a Unity Catalog volume directory holding a checkpoint.
func validateModelSource(field, v string) error {
	// The source is sent as written, so a space or newline copied at either end would
	// be part of the path. It is refused, not trimmed.
	if strings.TrimSpace(v) != v {
		return errWhitespaceAtEnd(field, v)
	}
	if strings.HasPrefix(v, loggedModelSourcePrefix) {
		if !loggedModelSourceRe().MatchString(v) {
			return fmt.Errorf("%s must name a logged model by its ID, as models:/m-<id>, got %q", field, v)
		}
		return nil
	}
	if err := validateVolumeDirectory(field, v); err != nil {
		return err
	}
	// The folder the path names is its last part, without the one "/" that may end the
	// path. A space at either end of that name is part of the name, so it is refused too.
	trimmed := strings.TrimSuffix(v, "/")
	if name := trimmed[strings.LastIndex(trimmed, "/")+1:]; strings.TrimSpace(name) != name {
		return fmt.Errorf("the folder name %q in %s can't start or end with whitespace, such as a space or newline: remove it", name, field)
	}
	return nil
}

// errWhitespaceAtEnd is the error for a model source with whitespace at either end.
func errWhitespaceAtEnd(field, v string) error {
	return fmt.Errorf("%s can't start or end with whitespace, such as a space or newline: remove it, got %q", field, v)
}

// validateVolumeDirectory checks a Unity Catalog volume directory the server
// copies into the version.
func validateVolumeDirectory(field, v string) error {
	if !strings.HasPrefix(v, volumeSourcePrefix) || serverLength(v) > maxVolumePathChars {
		return fmt.Errorf("%s must be a Unity Catalog volume directory as /Volumes/<catalog>/<schema>/<volume>/<path>, of at most %d characters, got %q", field, maxVolumePathChars, v)
	}
	// A path that ends before the volume names a catalog or a schema, which holds no
	// files to copy. The server is only asked on a real run, so a dry run would pass it.
	if !volumeDirectoryRe().MatchString(v) {
		return fmt.Errorf("%s must name a volume, as /Volumes/<catalog>/<schema>/<volume>/<path>, whose catalog, schema and volume names hold no space, \".\", \"/\" or backtick, got %q", field, v)
	}
	// Further down, an empty or blank part is a typo, and a ".." can climb back out
	// of the volume, to the schema or the catalog, so the path is taken only as
	// written. The first five parts are what the pattern matched; one "/" may end
	// the path.
	for _, part := range strings.Split(strings.TrimSuffix(v, "/"), "/")[5:] {
		switch {
		case strings.TrimSpace(part) == "":
			return fmt.Errorf("%s can't have an empty or blank part: remove the extra \"/\" or space, got %q", field, v)
		case part == "." || part == "..":
			return fmt.Errorf("%s can't have a \".\" or \"..\" part: write the folder's path in full, got %q", field, v)
		}
	}
	return nil
}

// validate checks the environment version and dependency lines.
func (e *registerEnvironmentConfig) validate() error {
	if e.Version == nil {
		return errors.New("engine.environment.version is required: the serverless environment to serve the command on, such as 6 or databricks_ai_v6")
	}
	if _, _, err := e.runtimeVersion(); err != nil {
		return err
	}
	if len(e.Dependencies) > maxDependencies {
		return fmt.Errorf("engine.environment.dependencies can list at most %d packages, got %d", maxDependencies, len(e.Dependencies))
	}
	for i, dependency := range e.Dependencies {
		if strings.TrimSpace(dependency) == "" {
			return fmt.Errorf("engine.environment.dependencies[%d] cannot be empty", i)
		}
	}
	return nil
}

// runtimeVersion is engine.environment.version as a version number, and whether it names
// the Databricks AI environment, as air run reads the same field.
func (e *registerEnvironmentConfig) runtimeVersion() (int, bool, error) {
	normalized, err := validateRuntimeVersion(e.Version.raw, "engine.environment.version")
	if err != nil {
		return 0, false, err
	}
	ai := strings.HasPrefix(normalized, databricksAIPrefix)
	major, err := strconv.Atoi(strings.TrimPrefix(normalized, databricksAIPrefix))
	if err != nil || major < 1 {
		return 0, false, fmt.Errorf("engine.environment.version must be a serverless environment version such as 6 or databricks_ai_v6, got %q", e.Version.raw)
	}
	return major, ai, nil
}

// validateRegistrationKey checks a registration key from the --idempotency-key flag
// against the server's rule.
func validateRegistrationKey(key string) error {
	if !registrationKeyRe().MatchString(key) {
		return fmt.Errorf("--idempotency-key must be 1 to 128 letters, digits, '.', '_' or '-', got %q", key)
	}
	return nil
}

// registrationRequest builds the request that registers the checkpoint under key: the
// file's fields as they are, with the environment version in its canonical form, such
// as 6 for "06" or databricks_ai_v6 for "Databricks_AI_v6". The version was validated
// when the config loaded; the server defaults an omitted task to llm/v1/chat.
func (c *registerConfig) registrationRequest(key string) registerModelPackageRequest {
	req := registerModelPackageRequest{ModelSource: c.ModelSource, UCModel: c.UCModel, IdempotencyKey: key}
	if c.Engine == nil {
		return req
	}
	major, ai, _ := c.Engine.Environment.runtimeVersion()
	version := strconv.Itoa(major)
	if ai {
		version = databricksAIPrefix + version
	}
	req.Engine = &modelPackageEngine{
		Environment: modelPackageEnvironment{Version: version, Dependencies: c.Engine.Environment.Dependencies},
		Command:     *c.Engine.Command,
	}
	if c.Engine.Task != nil {
		req.Engine.Task = *c.Engine.Task
	}
	return req
}

// registerSchema is the reflection walk over registerConfig, shared by
// `air models register -h config.<field>` and --override path validation.
func registerSchema() configField {
	return configField{
		path: configHelpRoot,
		help: `Registration YAML schema. For details on a field, pass its path to -h, for example:

    databricks air models register -h config.model_source

  A checkpoint served by a command of your own:
    model_source: /Volumes/main/weights/qwen3_30b_a3b
    uc_model: main.serving.qwen30b_sglang
    engine:
      environment:
        version: 6
        dependencies: [sglang==0.5.23]
      command: python -m sglang.launch_server --model-path qwen3_30b_a3b --attention-backend triton --sampling-backend pytorch --host 0.0.0.0 --port 8080

  A checkpoint served with dedicated inference:
    model_source: /Volumes/main/weights/gemma4_e4b
    uc_model: main.serving.gemma4

  A logged model, such as one a training run logged, served as it was logged:
    model_source: models:/m-0123456789abcdef0123456789abcdef
    uc_model: main.serving.fraud_scorer`,
		children: describeStruct(reflect.TypeFor[registerConfig](), configHelpRoot),
	}
}

// loadModelConfig reads a model command's YAML, applies --override entries against
// schema, and decodes it with unknown keys rejected, naming command's -h for the
// list of fields. With an empty path, the overrides alone make up the config. It also returns the document, in
// which a key set to null is still present. ctx is used only to log applied overrides.
// The caller validates the result.
func loadModelConfig[T any](ctx context.Context, path string, overrides []string, schema configField, command string) (*T, *yaml.Node, error) {
	var (
		document       *yaml.Node
		validationYAML []byte
		err            error
	)
	// Errors name the file, or the flag when the overrides are the whole config.
	name := path
	switch {
	case path == "":
		name = "from --override"
		document, validationYAML, err = overridesConfig(ctx, overrides, schema)
	case len(overrides) == 0:
		document, validationYAML, err = readRunConfigDocument(path, true)
	default:
		document, validationYAML, err = readConfigWithOverrides(ctx, path, overrides, schema, true)
	}
	if err != nil {
		return nil, nil, err
	}
	if len(document.Content) == 0 {
		return nil, nil, fmt.Errorf("config %s is empty", name)
	}
	if err := checkUnknownSchemaFields(name, document.Content[0], schema, command); err != nil {
		return nil, nil, err
	}
	// A line number is kept only for a file as written. With overrides the decoder reads
	// YAML rebuilt from the file, whose lines differ; without a file that YAML was never written.
	keepLines := path != "" && len(overrides) == 0
	if err := checkConfigValueTypes(name, validationYAML, schema); err != nil {
		return nil, nil, dropLines(keepLines, err)
	}
	cfg, err := decodeConfigReader[T](bytes.NewReader(validationYAML), name)
	return cfg, document, dropLines(keepLines, err)
}

// dropLines removes the line numbers from a config error unless keep is set. A decoder
// error is rebuilt from each problem's own message, since v4 joins the problems with "; "
// and a value may contain that too. A check error loses only the numbers that start its
// problems, so a value that names a line keeps it.
func dropLines(keep bool, err error) error {
	if keep || err == nil {
		return err
	}
	loadErrs, ok := errors.AsType[*yaml.LoadErrors](err)
	if !ok {
		return errors.New(problemLineRe().ReplaceAllString(err.Error(), "${1}"))
	}
	messages := make([]string, len(loadErrs.Errors))
	for i, problem := range loadErrs.Errors {
		messages[i] = problem.Message
	}
	// The path's prefix comes before the decoder's text, which is rebuilt as v4 builds it.
	prefix := strings.TrimSuffix(err.Error(), loadErrs.Error())
	return errors.New(prefix + "yaml: construct errors: " + strings.Join(messages, "; "))
}

// problemLineRe matches the line number that starts each of a check error's problems: the
// first after "invalid config <path>: " and each later one on its own indented line.
var problemLineRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(^invalid config [^\n]*?: |\n  )line \d+: `)
})

// overridesConfig builds a config from --override KEY=VALUE entries alone, checked
// against schema, for a command run without --file. It returns the YAML tree and
// its serialization, as readConfigWithOverrides does. An empty value, which unsets
// a file's field, is refused: here it could only come from an empty variable.
func overridesConfig(ctx context.Context, overrides []string, schema configField) (*yaml.Node, []byte, error) {
	entries, err := parseOverrides(overrides)
	if err != nil {
		return nil, nil, err
	}
	if err := validateOverridePaths(entries, schema); err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if strings.TrimSpace(e.raw) == "" {
			return nil, nil, fmt.Errorf("invalid --override %q: the value is empty, and without --file there is no field to unset", e.path)
		}
	}
	document := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{newMappingNode()}}
	if err := applyOverrides(ctx, document, entries); err != nil {
		return nil, nil, err
	}
	validationYAML, err := yaml.Marshal(document)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to serialize the --override entries: %w", err)
	}
	return document, validationYAML, nil
}
