package aircmd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// commandRegisterConfig is a checkpoint served by a command.
const commandRegisterConfig = `model_source: /Volumes/main/models/weights/qwen3_8b
uc_model: main.models.qwen
engine:
  environment:
    version: 6
    dependencies: [einops==0.8.0]
  command: python -m vllm.entrypoints.openai.api_server --model qwen3_8b --port 8080
  task: llm/v1/chat
`

// dedicatedRegisterConfig is a checkpoint served with dedicated inference.
const dedicatedRegisterConfig = `model_source: /Volumes/main/models/weights/qwen3_8b
uc_model: main.models.qwen
`

// loggedModelRegisterConfig is a logged model, served as it was logged.
const loggedModelRegisterConfig = `model_source: models:/m-0123456789abcdef0123456789abcdef
uc_model: main.models.fraud
`

func loadRegisterConfigText(t *testing.T, text string, overrides ...string) (*registerConfig, error) {
	t.Helper()
	return loadRegisterConfig(t.Context(), registerOptions{file: writeConfigFile(t, "register.yaml", text), overrides: overrides})
}

func TestLoadRegisterConfigVariant(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, commandRegisterConfig)
	require.NoError(t, err)
	assert.Equal(t, variantCommand, cfg.variant())

	cfg, err = loadRegisterConfigText(t, dedicatedRegisterConfig)
	require.NoError(t, err)
	assert.Equal(t, variantDedicated, cfg.variant())

	cfg, err = loadRegisterConfigText(t, loggedModelRegisterConfig)
	require.NoError(t, err)
	assert.Equal(t, variantLoggedModel, cfg.variant())
}

func TestLoadRegisterConfigLoggedModel(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, loggedModelRegisterConfig)
	require.NoError(t, err)
	assert.Equal(t, registerModelPackageRequest{
		ModelSource:    "models:/m-0123456789abcdef0123456789abcdef",
		UCModel:        "main.models.fraud",
		IdempotencyKey: "key-1",
	}, cfg.registrationRequest("key-1"))
}

func TestLoadRegisterConfigLoggedModelFromFlags(t *testing.T) {
	cfg, err := loadRegisterConfig(t.Context(), registerOptions{modelSource: "models:/m-0a1b", ucModel: "a.b.c"})
	require.NoError(t, err)
	assert.Equal(t, variantLoggedModel, cfg.variant())
}

func TestLoadRegisterConfigCommand(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, commandRegisterConfig)
	require.NoError(t, err)
	assert.Equal(t, registerModelPackageRequest{
		ModelSource:    "/Volumes/main/models/weights/qwen3_8b",
		UCModel:        "main.models.qwen",
		IdempotencyKey: "key-1",
		Engine: &modelPackageEngine{
			Environment: modelPackageEnvironment{Version: "6", Dependencies: []string{"einops==0.8.0"}},
			Command:     "python -m vllm.entrypoints.openai.api_server --model qwen3_8b --port 8080",
			Task:        "llm/v1/chat",
		},
	}, cfg.registrationRequest("key-1"))
}

func TestLoadRegisterConfigCommandTask(t *testing.T) {
	// The server serves llm/v1/chat for an omitted task.
	cfg, err := loadRegisterConfigText(t, dropLine("  task:")(commandRegisterConfig))
	require.NoError(t, err)
	assert.Empty(t, cfg.registrationRequest("k").Engine.Task)

	cfg, err = loadRegisterConfigText(t, replaceFirst("task: llm/v1/chat", "task: llm/v1/audio/transcriptions")(commandRegisterConfig))
	require.NoError(t, err)
	assert.Equal(t, "llm/v1/audio/transcriptions", cfg.registrationRequest("k").Engine.Task)
}

func TestLoadRegisterConfigCommandOnDatabricksAI(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, replaceFirst("    version: 6\n", "    version: Databricks_AI_v6\n")(commandRegisterConfig))
	require.NoError(t, err)
	assert.Equal(t, modelPackageEnvironment{Version: "databricks_ai_v6", Dependencies: []string{"einops==0.8.0"}}, cfg.registrationRequest("k").Engine.Environment)
}

func TestRegistrationRequestSendsTheCanonicalVersion(t *testing.T) {
	for given, want := range map[string]string{
		"6":                 "6",
		`"06"`:              "6",
		"databricks_ai_v6":  "databricks_ai_v6",
		"Databricks_AI_v06": "databricks_ai_v6",
	} {
		cfg, err := loadRegisterConfigText(t, replaceFirst("    version: 6\n", "    version: "+given+"\n")(commandRegisterConfig))
		require.NoError(t, err, given)
		assert.Equal(t, want, cfg.registrationRequest("k").Engine.Environment.Version, given)
	}
}

func TestLoadRegisterConfigDedicated(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, dedicatedRegisterConfig)
	require.NoError(t, err)
	assert.Equal(t, registerModelPackageRequest{
		ModelSource:    "/Volumes/main/models/weights/qwen3_8b",
		UCModel:        "main.models.qwen",
		IdempotencyKey: "key-1",
	}, cfg.registrationRequest("key-1"))
}

func TestLoadRegisterConfigFromFlags(t *testing.T) {
	cfg, err := loadRegisterConfig(t.Context(), registerOptions{modelSource: "/Volumes/main/models/weights/gemma", ucModel: "main.models.gemma"})
	require.NoError(t, err)
	assert.Equal(t, &registerConfig{ModelSource: "/Volumes/main/models/weights/gemma", UCModel: "main.models.gemma"}, cfg)
}

func TestLoadRegisterConfigFlagsOverrideTheFile(t *testing.T) {
	cfg, err := loadRegisterConfig(t.Context(), registerOptions{
		file:        writeConfigFile(t, "register.yaml", commandRegisterConfig),
		modelSource: "/Volumes/main/models/weights/other",
		ucModel:     "main.models.other",
	})
	require.NoError(t, err)
	assert.Equal(t, "/Volumes/main/models/weights/other", cfg.ModelSource)
	assert.Equal(t, "main.models.other", cfg.UCModel)
	assert.Equal(t, variantCommand, cfg.variant())
}

func TestLoadRegisterConfigRefusesAnEmptyEngine(t *testing.T) {
	const want = "engine is empty: set engine.command and engine.environment, or remove engine: a checkpoint is then served with dedicated inference, and a logged model is served as it was logged"
	_, err := loadRegisterConfigText(t, dedicatedRegisterConfig+"engine:\n  # command: python serve.py\n")
	assert.ErrorContains(t, err, want)
	_, err = loadRegisterConfigText(t, loggedModelRegisterConfig+"engine:\n  # command: python serve.py\n")
	assert.ErrorContains(t, err, want)
}

func TestLoadRegisterConfigChecksFlagsByName(t *testing.T) {
	tests := []struct {
		name    string
		opts    registerOptions
		wantErr string
	}{
		{
			name:    "an empty model source",
			opts:    registerOptions{ucModel: "a.b.c", flagsSet: map[string]bool{modelSourceFlag: true}},
			wantErr: "--model-source cannot be empty",
		},
		{
			name:    "an empty model over a file",
			opts:    registerOptions{file: "unused.yaml", flagsSet: map[string]bool{ucModelFlag: true}},
			wantErr: "--uc-model cannot be empty",
		},
		{
			name:    "a bad model source",
			opts:    registerOptions{modelSource: "/dbfs/w", ucModel: "a.b.c"},
			wantErr: `--model-source must be a Unity Catalog volume directory as /Volumes/<catalog>/<schema>/<volume>/<path>, of at most 1024 characters, got "/dbfs/w"`,
		},
		{
			name:    "a model source that ends before the volume",
			opts:    registerOptions{modelSource: "/Volumes/a/b", ucModel: "a.b.c"},
			wantErr: `--model-source must name a volume, as /Volumes/<catalog>/<schema>/<volume>/<path>, whose catalog, schema and volume names hold no space, ".", "/" or backtick, got "/Volumes/a/b"`,
		},
		{
			name:    "a bad model",
			opts:    registerOptions{modelSource: "/Volumes/a/b/c/w", ucModel: "qwen"},
			wantErr: `--uc-model must be a Unity Catalog model name as <catalog>.<schema>.<model>, got "qwen"`,
		},
		{
			name:    "a registered model version",
			opts:    registerOptions{modelSource: "models:/fraud/1", ucModel: "a.b.c"},
			wantErr: `--model-source must name a logged model by its ID, as models:/m-<id>, got "models:/fraud/1"`,
		},
		{
			name:    "a model source with a trailing space",
			opts:    registerOptions{modelSource: "/Volumes/main/models/weights/qwen3_8b ", ucModel: "a.b.c"},
			wantErr: `--model-source can't start or end with whitespace, such as a space or newline: remove it, got "/Volumes/main/models/weights/qwen3_8b "`,
		},
		{
			name:    "a logged model with a trailing newline",
			opts:    registerOptions{modelSource: "models:/m-0123456789abcdef0123456789abcdef\n", ucModel: "a.b.c"},
			wantErr: `--model-source can't start or end with whitespace, such as a space or newline: remove it, got "models:/m-0123456789abcdef0123456789abcdef\n"`,
		},
		{
			name:    "a quoted override with a trailing space",
			opts:    registerOptions{overrides: []string{`model_source="/Volumes/main/models/weights/qwen3_8b "`, "uc_model=a.b.c"}},
			wantErr: `model_source can't start or end with whitespace, such as a space or newline: remove it, got "/Volumes/main/models/weights/qwen3_8b "`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadRegisterConfig(t.Context(), tt.opts)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// Only the ends of the source, and of its last folder name, are refused for whitespace.
// A folder in the middle of the path may end in a space.
func TestValidateModelSourceRefusesWhitespaceAtTheEnds(t *testing.T) {
	for _, v := range []string{
		"/Volumes/main/models/weights/qwen3_8b ",
		" /Volumes/main/models/weights/qwen3_8b",
		"/Volumes/main/models/weights/qwen3_8b\n",
		"\t/Volumes/main/models/weights/qwen3_8b",
		"models:/m-0123456789abcdef0123456789abcdef ",
	} {
		assert.ErrorContains(t, validateModelSource("--model-source", v), "--model-source can't start or end with whitespace", v)
	}
	// A space at either end of the last folder name is reported as that folder's name.
	assert.EqualError(t, validateModelSource("--model-source", "/Volumes/main/models/weights/qwen3_8b /"),
		`the folder name "qwen3_8b " in --model-source can't start or end with whitespace, such as a space or newline: remove it`)
	assert.EqualError(t, validateModelSource("--model-source", "/Volumes/main/models/weights/ qwen3_8b"),
		`the folder name " qwen3_8b" in --model-source can't start or end with whitespace, such as a space or newline: remove it`)
	assert.NoError(t, validateModelSource("--model-source", "/Volumes/main/models/weights/qwen3_8b /base"))
}

func TestValidateVolumeDirectoryNeedsAVolume(t *testing.T) {
	for _, v := range []string{
		"/Volumes/", "/Volumes/main", "/Volumes/main/", "/Volumes/main/models", "/Volumes/main/models/",
		// A part that is empty, blank or dots is no name.
		"/Volumes/main//weights/qwen3_8b", "/Volumes//models/weights", "/Volumes/main/models/ ", "/Volumes/ /models/weights",
		"/Volumes/./models/weights", "/Volumes/main/../weights", "/Volumes/main/models/..",
		// Nor is one that holds a space, a dot or a control character.
		"/Volumes/main/models/my vol/x", "/Volumes/main/models/v1.0/x", "/Volumes/ma\x00in/models/weights", "/Volumes/main/models/weights\x7f",
	} {
		assert.EqualError(t, validateVolumeDirectory("model_source", v), fmt.Sprintf(`model_source must name a volume, as /Volumes/<catalog>/<schema>/<volume>/<path>, whose catalog, schema and volume names hold no space, ".", "/" or backtick, got %q`, v))
	}
	// After the volume, an empty or blank part is a typo.
	for _, v := range []string{"/Volumes/main/models/weights//qwen3_8b", "/Volumes/main/models/weights/ ", "/Volumes/main/models/weights/qwen3_8b/ /base", "/Volumes/main/models/weights//"} {
		assert.EqualError(t, validateVolumeDirectory("model_source", v), fmt.Sprintf(`model_source can't have an empty or blank part: remove the extra "/" or space, got %q`, v))
	}
	// Dots after the volume can lead back out of it.
	for _, v := range []string{"/Volumes/main/models/weights/..", "/Volumes/main/models/weights/../..", "/Volumes/main/models/weights/./qwen3_8b", "/Volumes/main/models/weights/qwen3_8b/../../other"} {
		assert.EqualError(t, validateVolumeDirectory("model_source", v), fmt.Sprintf(`model_source can't have a "." or ".." part: write the folder's path in full, got %q`, v))
	}
	// After the volume a name may hold dots and spaces. A volume itself is a
	// directory, and one "/" may end the path.
	for _, v := range []string{
		"/Volumes/main/models/weights", "/Volumes/main/models/weights/", "/Volumes/main/models/weights/qwen3_8b", "/Volumes/main/models/weights/qwen3_8b/",
		"/Volumes/main/models/weights/qwen3.5/v1.0", "/Volumes/main/models/weights/my checkpoint",
	} {
		assert.NoError(t, validateVolumeDirectory("model_source", v))
	}
}

func TestLoadRegisterConfigNeedsAFileOrBothFlags(t *testing.T) {
	for _, opts := range []registerOptions{
		{},
		{modelSource: "/Volumes/a/b/c/w"},
		{ucModel: "a.b.c"},
	} {
		_, err := loadRegisterConfig(t.Context(), opts)
		assert.ErrorContains(t, err, "set --file, or both --model-source and --uc-model")
	}
}

// An agent can register a checkpoint served by a command without writing a file.
func TestLoadRegisterConfigFromOverridesWithoutAFile(t *testing.T) {
	engine := []string{"engine.command=python serve.py --port 8080", "engine.environment.version=6"}
	cfg, err := loadRegisterConfig(t.Context(), registerOptions{modelSource: "/Volumes/a/b/c/w", ucModel: "a.b.c", overrides: engine})
	require.NoError(t, err)
	assert.Equal(t, variantCommand, cfg.variant())
	request := cfg.registrationRequest("k")
	assert.Equal(t, "/Volumes/a/b/c/w", request.ModelSource)
	assert.Equal(t, "python serve.py --port 8080", request.Engine.Command)
	assert.Equal(t, "6", request.Engine.Environment.Version)

	// The overrides can carry every field.
	cfg, err = loadRegisterConfig(t.Context(), registerOptions{overrides: append([]string{"model_source=/Volumes/a/b/c/w", "uc_model=a.b.c"}, engine...)})
	require.NoError(t, err)
	assert.Equal(t, "a.b.c", cfg.UCModel)

	// A flag wins over an override of the same field, as it does over a file.
	cfg, err = loadRegisterConfig(t.Context(), registerOptions{modelSource: "/Volumes/a/b/c/w", ucModel: "a.b.c", overrides: append([]string{"uc_model=x.y.z"}, engine...)})
	require.NoError(t, err)
	assert.Equal(t, "a.b.c", cfg.UCModel)

	// Without the source or the model, the error still says how to give them.
	_, err = loadRegisterConfig(t.Context(), registerOptions{overrides: engine})
	assert.EqualError(t, err, "set --file, or both --model-source and --uc-model")
	// What is unknown or missing in the overrides is named as it would be in a file.
	flags := registerOptions{modelSource: "/Volumes/a/b/c/w", ucModel: "a.b.c"}
	flags.overrides = []string{"engine.workers=2"}
	_, err = loadRegisterConfig(t.Context(), flags)
	assert.ErrorContains(t, err, `"workers" is not a known field`)
	flags.overrides = []string{"engine.environment.version=6"}
	_, err = loadRegisterConfig(t.Context(), flags)
	assert.ErrorContains(t, err, "command")
	// An empty value unsets a file's field. Without a file it is an empty variable.
	flags.overrides = append([]string{"engine.task="}, engine...)
	_, err = loadRegisterConfig(t.Context(), flags)
	assert.EqualError(t, err, `invalid --override "engine.task": the value is empty, and without --file there is no field to unset`)
}

func TestRegisterConfigValidation(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(string) string
		wantErr string
	}{
		{
			name:    "no model source",
			edit:    dropLine("model_source:"),
			wantErr: `model_source must be a Unity Catalog volume directory as /Volumes/<catalog>/<schema>/<volume>/<path>, of at most 1024 characters, got ""`,
		},
		{
			name:    "a logged model with an engine",
			edit:    replaceFirst("/Volumes/main/models/weights/qwen3_8b", "models:/m-0123456789abcdef0123456789abcdef"),
			wantErr: "a logged model is served as it was logged, with its own environment: remove engine",
		},
		{
			name:    "a logged model with an uppercase ID",
			edit:    replaceFirst("/Volumes/main/models/weights/qwen3_8b", "models:/m-0123456789ABCDEF"),
			wantErr: `model_source must name a logged model by its ID, as models:/m-<id>, got "models:/m-0123456789ABCDEF"`,
		},
		{
			name:    "path outside volumes",
			edit:    replaceFirst("/Volumes/main/models/weights/qwen3_8b", "/dbfs/weights"),
			wantErr: "model_source must be a Unity Catalog volume directory",
		},
		{
			name:    "path that ends before the volume",
			edit:    replaceFirst("/Volumes/main/models/weights/qwen3_8b", "/Volumes/main/models"),
			wantErr: `model_source must name a volume, as /Volumes/<catalog>/<schema>/<volume>/<path>, whose catalog, schema and volume names hold no space, ".", "/" or backtick, got "/Volumes/main/models"`,
		},
		{
			name:    "path too long",
			edit:    replaceFirst("/Volumes/main/models/weights/qwen3_8b", "/Volumes/"+strings.Repeat("a", 1100)),
			wantErr: "of at most 1024 characters",
		},
		{
			name:    "path too long in characters",
			edit:    replaceFirst("/Volumes/main/models/weights/qwen3_8b", "/Volumes/"+strings.Repeat("é", 1020)),
			wantErr: "model_source must be a Unity Catalog volume directory",
		},
		{
			name:    "no model name",
			edit:    dropLine("uc_model:"),
			wantErr: `uc_model must be a Unity Catalog model name as <catalog>.<schema>.<model>, got ""`,
		},
		{
			name:    "bad model name",
			edit:    replaceFirst("uc_model: main.models.qwen", "uc_model: qwen"),
			wantErr: "uc_model must be a Unity Catalog model name",
		},
		{
			name:    "a quoted model source with a trailing space",
			edit:    replaceFirst("model_source: /Volumes/main/models/weights/qwen3_8b", `model_source: "/Volumes/main/models/weights/qwen3_8b "`),
			wantErr: `model_source can't start or end with whitespace, such as a space or newline: remove it, got "/Volumes/main/models/weights/qwen3_8b "`,
		},
		{
			name:    "backticked model name",
			edit:    replaceFirst("uc_model: main.models.qwen", "uc_model: main.models.`qwen`"),
			wantErr: "uc_model must be a Unity Catalog model name",
		},
		{
			name:    "engine without a command",
			edit:    dropLine("  command:"),
			wantErr: "engine.command is required",
		},
		{
			name:    "empty command",
			edit:    replaceFirst("command: python -m vllm.entrypoints.openai.api_server --model qwen3_8b --port 8080", `command: " "`),
			wantErr: "engine.command cannot be empty",
		},
		{
			name:    "command too long",
			edit:    replaceFirst("command: python", "command: python "+strings.Repeat("x", maxServingCommandChars)),
			wantErr: "engine.command must be at most 32768 characters",
		},
		{
			name:    "empty task",
			edit:    replaceFirst("task: llm/v1/chat", `task: " "`),
			wantErr: "engine.task cannot be empty; leave it out to serve llm/v1/chat",
		},
		{
			name:    "engine without an environment",
			edit:    dropBlock("  environment:"),
			wantErr: "engine.environment is required",
		},
		{
			name:    "environment without a version",
			edit:    dropLine("    version:"),
			wantErr: "engine.environment.version is required",
		},
		{
			name:    "AI environment before version 5",
			edit:    replaceFirst("    version: 6\n", "    version: databricks_ai_v4\n"),
			wantErr: "databricks_ai_v in engine.environment.version requires AI Runtime version 5 or higher",
		},
		{
			name:    "bad environment version",
			edit:    replaceFirst("    version: 6\n", "    version: six\n"),
			wantErr: "unsupported client image version",
		},
		{
			name:    "zero environment version",
			edit:    replaceFirst("    version: 6\n", "    version: 0\n"),
			wantErr: "engine.environment.version must be a serverless environment version such as 6 or databricks_ai_v6",
		},
		{
			name:    "empty dependency",
			edit:    replaceFirst("[einops==0.8.0]", `[""]`),
			wantErr: "engine.environment.dependencies[0] cannot be empty",
		},
		{
			name:    "an unknown field",
			edit:    appendText("mlflow_experiment_path: /Shared/qwen\n"),
			wantErr: `line 9: unknown field "mlflow_experiment_path"; run "databricks air models register -h config" for the list of fields`,
		},
		{
			name:    "a serve field",
			edit:    appendText("endpoint_name: qwen-chat\n"),
			wantErr: `line 9: unknown field "endpoint_name"; run "databricks air models register -h config" for the list of fields`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadRegisterConfigText(t, tt.edit(commandRegisterConfig))
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestRegisterConfigCountsCharactersNotBytes(t *testing.T) {
	// 990 two-byte characters fit the 1,024-character cap on a volume path.
	_, err := loadRegisterConfigText(t, replaceFirst("/Volumes/main/models/weights/qwen3_8b", "/Volumes/main/models/weights/"+strings.Repeat("é", 990))(commandRegisterConfig))
	assert.NoError(t, err)
}

func TestLoadRegisterConfigOverride(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, commandRegisterConfig, "engine.environment.version=5")
	require.NoError(t, err)
	assert.Equal(t, "5", cfg.registrationRequest("k").Engine.Environment.Version)

	_, err = loadRegisterConfigText(t, commandRegisterConfig, "engine.workers=2")
	assert.ErrorContains(t, err, `"workers" is not a known field`)
}

// A command is full of YAML syntax, which would cut it short or refuse it.
func TestLoadRegisterConfigOverrideKeepsACommandAsWritten(t *testing.T) {
	tests := []struct {
		name     string
		override string
		want     string
	}{
		{"a hash after a space", "engine.command=python serve.py --port 8080 # keep this", "python serve.py --port 8080 # keep this"},
		{"a colon before a space", "engine.command=python serve.py --label a: b", "python serve.py --label a: b"},
		{"a leading hash", "engine.command=#!/bin/sh -c serve", "#!/bin/sh -c serve"},
		{"a leading dash", "engine.command=- python serve.py", "- python serve.py"},
		{"a leading bang", "engine.command=!python serve.py", "!python serve.py"},
		{"a quoted word, then more", `engine.command="python serve.py" --port 8080`, `"python serve.py" --port 8080`},
		{"an unclosed quote", `engine.command=echo "a`, `echo "a`},
		{"a second YAML document", "engine.command=python a.py\n---\npython b.py", "python a.py\n---\npython b.py"},
		// Where YAML reads the same text, its reading is kept, as it was before.
		{"a line break folds into a space", "engine.command=python serve.py\n--port 8080", "python serve.py --port 8080"},
		{"surrounding spaces are dropped", "engine.command=  python serve.py  ", "python serve.py"},
		{"a quoted value loses its quotes", `engine.command="python serve.py # quoted"`, "python serve.py # quoted"},
		{"a block scalar keeps its lines", "engine.command=|-\n  python a.py\n  python b.py", "python a.py\npython b.py"},
		{"a plain value", "engine.command=python serve.py", "python serve.py"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadRegisterConfigText(t, commandRegisterConfig, tt.override)
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.registrationRequest("k").Engine.Command)
		})
	}

	// An empty value or a null still unsets the field, as for every other field.
	for _, empty := range []string{"engine.command=", "engine.command=null", "engine.command=~"} {
		_, err := loadRegisterConfigText(t, commandRegisterConfig, empty)
		assert.ErrorContains(t, err, "command", empty)
	}

	// A field that isn't a command is still read as YAML, so a comment is dropped.
	cfg, err := loadRegisterConfigText(t, commandRegisterConfig, "uc_model=main.models.other # the copy")
	require.NoError(t, err)
	assert.Equal(t, "main.models.other", cfg.UCModel)
}

func TestLoadRegisterConfigRejectsEmptyFile(t *testing.T) {
	_, err := loadRegisterConfigText(t, "")
	assert.ErrorContains(t, err, "is empty")
}

func TestRegisterSchemaHelp(t *testing.T) {
	root, err := resolveSchemaField(registerSchema(), "config")
	require.NoError(t, err)
	var out strings.Builder
	renderConfigField(&out, registerCommandPath, root, nil, false)
	assert.Contains(t, out.String(), "    databricks air models register -h config.model_source\n")

	field, err := resolveSchemaField(registerSchema(), "engine.environment.version")
	require.NoError(t, err)
	assert.Equal(t, "yes", field.required)

	_, err = resolveSchemaField(registerSchema(), "model_sorce")
	assert.ErrorContains(t, err, `did you mean "model_source"?`)
}

// The examples in the schema help must load, so the help can't drift from the YAML.
func TestRegisterSchemaHelpExamplesLoad(t *testing.T) {
	for _, example := range helpExamples(t, registerSchema(), 3) {
		_, err := loadRegisterConfigText(t, example)
		assert.NoError(t, err, example)
	}
}

// helpExamples returns the YAML examples in a schema's help: the blocks after its
// opening sentence and -h example, without their titles and indentation.
func helpExamples(t *testing.T, schema configField, want int) []string {
	t.Helper()
	blocks := strings.Split(schema.help, "\n\n  ")[2:]
	require.Len(t, blocks, want)
	var examples []string
	for _, block := range blocks {
		_, body, _ := strings.Cut(block, ":\n")
		var lines []string
		for line := range strings.SplitSeq(body, "\n") {
			lines = append(lines, strings.TrimPrefix(line, "    "))
		}
		examples = append(examples, strings.Join(lines, "\n")+"\n")
	}
	return examples
}

func replaceFirst(old, with string) func(string) string {
	return func(s string) string {
		if !strings.Contains(s, old) {
			panic("fixture does not contain " + old)
		}
		return strings.Replace(s, old, with, 1)
	}
}

func appendText(extra string) func(string) string {
	return func(s string) string { return s + extra }
}

// dropLine removes the first line starting with prefix.
func dropLine(prefix string) func(string) string {
	return func(s string) string {
		lines := strings.SplitAfter(s, "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, prefix) {
				return strings.Join(append(lines[:i:i], lines[i+1:]...), "")
			}
		}
		panic("fixture has no line starting with " + prefix)
	}
}

// dropBlock removes the first line starting with prefix, a key at the indentation
// prefix has, and the lines indented under it.
func dropBlock(prefix string) func(string) string {
	nested := strings.Repeat(" ", len(prefix)-len(strings.TrimLeft(prefix, " "))) + "  "
	return func(s string) string {
		var kept []string
		dropping, dropped := false, false
		for _, line := range strings.SplitAfter(s, "\n") {
			switch {
			case !dropped && strings.HasPrefix(line, prefix):
				dropping, dropped = true, true
			case dropping && strings.HasPrefix(line, nested):
			default:
				dropping = false
				kept = append(kept, line)
			}
		}
		if !dropped {
			panic("fixture has no line starting with " + prefix)
		}
		return strings.Join(kept, "")
	}
}
