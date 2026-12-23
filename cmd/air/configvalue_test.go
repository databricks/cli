package aircmd

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// valueKinds has a field of each kind the register and serve schemas use.
type valueKinds struct {
	Title   *string      `yaml:"title"`
	Number  *wholeNumber `yaml:"number"`
	Items   []string     `yaml:"items"`
	Block   *valueBlock  `yaml:"block"`
	Version *stringOrInt `yaml:"version"`
}

type valueBlock struct {
	Name *string `yaml:"name"`
}

func TestCheckConfigValueTypesCoversSchemaKinds(t *testing.T) {
	schema := configField{path: configHelpRoot, children: describeStruct(reflect.TypeFor[valueKinds](), configHelpRoot)}
	tests := []struct {
		name string
		yaml string
		// want is the full error; empty means no error.
		want string
	}{
		{
			name: "text given a list",
			yaml: "title: [a]\n",
			want: "invalid config k.yaml: line 1: title must be string",
		},
		{
			name: "whole number given text",
			yaml: "number: soon\n",
			want: `invalid config k.yaml: line 1: number: "soon" is not a whole number`,
		},
		{
			name: "whole number given a float, which it refuses",
			yaml: "number: 1.0\n",
			want: `invalid config k.yaml: line 1: number: "1.0" is not a whole number`,
		},
		{
			name: "whole number given a list",
			yaml: "number: [1]\n",
			want: "invalid config k.yaml: line 1: number must be int",
		},
		{
			name: "list of text given a block",
			yaml: "items: {a: b}\n",
			want: "invalid config k.yaml: line 1: items must be list of string",
		},
		{
			name: "list of text given a block in its list",
			yaml: "items: [{a: b}]\n",
			want: "invalid config k.yaml: line 1: items must be list of string",
		},
		{
			name: "block given text",
			yaml: "block: x\n",
			want: "invalid config k.yaml: line 1: block must be a block with fields name",
		},
		{
			name: "field of a block given a list",
			yaml: "block: {name: [a]}\n",
			want: "invalid config k.yaml: line 1: block.name must be string",
		},
		{
			name: "text or whole number given a block",
			yaml: "version: {a: b}\n",
			want: "invalid config k.yaml: line 1: version must be string or int",
		},
		{
			name: "text or whole number given text",
			yaml: "version: abc\n",
		},
		{
			name: "an empty value is left to the decoder",
			yaml: "title:\nblock:\n",
		},
		{
			name: "several problems are all named",
			yaml: "title: [a]\nnumber: soon\n",
			want: "invalid config k.yaml:\n  line 1: title must be string\n  line 2: number: \"soon\" is not a whole number",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkConfigValueTypes("k.yaml", []byte(tt.yaml), schema)
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.want)
		})
	}
}

// unusedKinds has fields of kinds the register and serve schemas don't use.
type unusedKinds struct {
	Flag  *bool    `yaml:"flag"`
	Ratio *float64 `yaml:"ratio"`
}

// TestCheckConfigValueTypesLeavesUnusedKindsToTheDecoder checks that a kind with no
// message here is not reported by the check, so the decoder reports the value.
func TestCheckConfigValueTypesLeavesUnusedKindsToTheDecoder(t *testing.T) {
	schema := configField{path: configHelpRoot, children: describeStruct(reflect.TypeFor[unusedKinds](), configHelpRoot)}
	require.NoError(t, checkConfigValueTypes("k.yaml", []byte("flag: [a]\nratio: [1]\n"), schema))
}

// TestRunConfigKeepsTheDecoderMessages pins air run's messages for wrong types. The
// type check runs only for register and serve, so run keeps the decoder's words.
func TestRunConfigKeepsTheDecoderMessages(t *testing.T) {
	tests := []struct {
		name  string
		extra string
		want  string
	}{
		{
			name:  "whole number given text",
			extra: "timeout_minutes: soon\n",
			want:  "yaml: construct errors: line 7: cannot construct !!str `soon` into int",
		},
		{
			name:  "list given text",
			extra: "containers: foo\n",
			want:  "yaml: construct errors: line 7: cannot construct !!str `foo` into []aircmd.containerConfig",
		},
		{
			name:  "block of name and value pairs given a list",
			extra: "env_variables: [a]\n",
			want:  "yaml: construct errors: line 7: cannot construct !!seq into map[string]string",
		},
		{
			name:  "list of whole numbers given text in a list item",
			extra: "containers:\n  - name: a\n    ranks: [1, x]\n",
			want:  "yaml: construct errors: line 9: cannot construct !!str `x` into int",
		},
		{
			name:  "block given a single value",
			extra: "environment: foo\n",
			want:  "yaml: construct errors: line 7: cannot construct !!str `foo` into aircmd.environmentConfig",
		},
		{
			name:  "whole number given an integral float is accepted",
			extra: "timeout_minutes: 1.0\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, minimalConfig+tt.extra)
			_, err := loadRunConfig(path)
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, "invalid config "+path+": "+tt.want)
		})
	}

	t.Run("top level list", func(t *testing.T) {
		path := writeConfig(t, "- a\n- b\n")
		_, err := loadRunConfig(path)
		require.EqualError(t, err, "invalid config "+path+": yaml: construct errors: line 1: cannot construct !!seq into aircmd.runConfig")
	})
}

func TestRegisterConfigValueTypeErrors(t *testing.T) {
	const head = "model_source: /Volumes/main/models/weights/qwen3_8b\nuc_model: main.models.qwen\n"
	tests := []struct {
		name string
		text string
		want string
	}{
		{
			name: "engine given a single value",
			text: head + "engine: vllm\n",
			want: "line 3: engine must be a block with fields command, environment, task",
		},
		{
			name: "dependencies given one requirement line",
			text: replaceFirst("dependencies: [einops==0.8.0]", "dependencies: einops==0.8.0")(commandRegisterConfig),
			want: "line 6: engine.environment.dependencies must be list of string",
		},
		{
			name: "dependencies given a block",
			text: replaceFirst("dependencies: [einops==0.8.0]", "dependencies: {einops: 0.8.0}")(commandRegisterConfig),
			want: "line 6: engine.environment.dependencies must be list of string",
		},
		{
			name: "command given a list",
			text: head + "engine:\n  environment:\n    version: 6\n  command: [python, -m]\n",
			want: "line 6: engine.command must be string",
		},
		{
			name: "environment given a single value",
			text: head + "engine:\n  environment: 6\n  command: python -m vllm\n",
			want: "line 4: engine.environment must be a block with fields dependencies, version",
		},
		{
			name: "version given a list",
			text: head + "engine:\n  environment:\n    version: [6]\n    dependencies: [einops==0.8.0]\n  command: python -m vllm\n",
			want: "line 5: engine.environment.version must be string or int",
		},
		{
			name: "model source given a list",
			text: "model_source: [a]\nuc_model: main.models.qwen\n",
			want: "line 1: model_source must be string",
		},
		{
			name: "config given a single value",
			text: "just a name\n",
			want: "line 1: config must be a block with fields engine, model_source, uc_model",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfigFile(t, "register.yaml", tt.text)
			_, err := loadRegisterConfig(t.Context(), registerOptions{file: path})
			require.EqualError(t, err, "invalid config "+path+": "+tt.want)
			assertNoGoTypeNames(t, err)
		})
	}
}

func TestRegisterConfigVersionWithOverrides(t *testing.T) {
	// With an override the line is left out: the decoder reads YAML rebuilt from the file.
	path := writeConfigFile(t, "register.yaml", "\n"+commandRegisterConfig)
	_, err := loadRegisterConfig(t.Context(), registerOptions{file: path, overrides: []string{"engine.environment.version=[6]"}})
	require.EqualError(t, err, "invalid config "+path+": engine.environment.version must be string or int")
	assertNoGoTypeNames(t, err)

	_, err = loadRegisterConfig(t.Context(), registerOptions{overrides: []string{"engine.environment.version=[6]"}})
	assert.EqualError(t, err, "invalid config from --override: engine.environment.version must be string or int")
}

func TestServeConfigValueTypeErrors(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{
			name: "replicas given a fraction",
			text: minimalServeConfig + "compute:\n  gpu:\n    min_replicas: 1.5\n",
			want: `line 5: compute.gpu.min_replicas: "1.5" is not a whole number`,
		},
		{
			name: "replicas given a list",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: [1]}}\n",
			want: "line 3: compute.gpu.min_replicas must be int",
		},
		{
			name: "replicas given a quoted number",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: \"2\"}}\n",
			want: "line 3: compute.gpu.min_replicas is quoted: write 2 without quotes",
		},
		{
			name: "replicas given a quoted octal-looking number advise the decimal value",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: \"010\"}}\n",
			want: "line 3: compute.gpu.min_replicas is quoted: write 10 without quotes",
		},
		{
			name: "replicas given a quoted hex number advise no value",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: \"0x10\"}}\n",
			want: "line 3: compute.gpu.min_replicas is quoted: write the number without quotes",
		},
		{
			name: "replicas given an exponent past the range",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: 1e20}}\n",
			want: "line 3: compute.gpu.min_replicas is too large for a whole number",
		},
		{
			name: "replicas given a negative exponent past the range",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: -1e20}}\n",
			want: "line 3: compute.gpu.min_replicas is too small for a whole number",
		},
		{
			name: "replicas given a decimal that overflows a float",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: 1e400}}\n",
			want: "line 3: compute.gpu.min_replicas is too large for a whole number",
		},
		{
			name: "replicas given inf as text",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: inf}}\n",
			want: `line 3: compute.gpu.min_replicas: "inf" is not a whole number`,
		},
		{
			name: "replicas too large",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: 99999999999999999999}}\n",
			want: "line 3: compute.gpu.min_replicas is too large for a whole number",
		},
		{
			name: "replicas too small",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: -99999999999999999999}}\n",
			want: "line 3: compute.gpu.min_replicas is too small for a whole number",
		},
		{
			name: "a long value is shortened",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: " + strings.Repeat("x", 50) + "}}\n",
			want: `line 3: compute.gpu.min_replicas: "` + strings.Repeat("x", 40) + `"... is not a whole number`,
		},
		{
			name: "a newline in a value shows as \\n",
			text: minimalServeConfig + "compute: {gpu: {min_replicas: \"a\\nb\"}}\n",
			want: `line 3: compute.gpu.min_replicas: "a\nb" is not a whole number`,
		},
		{
			name: "accelerator given a block",
			text: minimalServeConfig + "compute: {gpu: {accelerator_type: {name: GPU_1xA10}}}\n",
			want: "line 3: compute.gpu.accelerator_type must be string",
		},
		{
			name: "compute given a single value",
			text: minimalServeConfig + "compute: 4\n",
			want: "line 3: compute must be a block with fields gpu, mode, model_units",
		},
		{
			name: "config given a single value",
			text: "just a name\n",
			want: "line 1: config must be a block with fields compute, endpoint_name, engine, model_version, uc_model",
		},
		{
			name: "a field beside an alias is still checked",
			text: minimalServeConfig + "compute:\n  gpu:\n    min_replicas: &n 2\n    max_replicas: *n\n    accelerator_type: [x]\n",
			want: "line 7: compute.gpu.accelerator_type must be string",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfigFile(t, "serve.yaml", tt.text)
			_, err := loadServeConfig(t.Context(), serveOptions{file: path})
			require.EqualError(t, err, "invalid config "+path+": "+tt.want)
			assertNoGoTypeNames(t, err)
		})
	}
}

// TestServeConfigValueTypeLinesWithOverrides checks when a line number is kept: for a
// file as written, but not once overrides are applied, since the decoder then reads
// YAML rebuilt from the file.
func TestServeConfigValueTypeLinesWithOverrides(t *testing.T) {
	// The blank first line moves the bad value to line 7 of the file.
	text := "\n" + minimalServeConfig + "\ncompute:\n  gpu:\n    min_replicas: 1.5\n"

	t.Run("a file with no override keeps the line", func(t *testing.T) {
		path := writeConfigFile(t, "serve.yaml", text)
		_, err := loadServeConfig(t.Context(), serveOptions{file: path})
		require.EqualError(t, err, `invalid config `+path+`: line 7: compute.gpu.min_replicas: "1.5" is not a whole number`)
	})

	t.Run("a file with an override drops the line", func(t *testing.T) {
		path := writeConfigFile(t, "serve.yaml", text)
		_, err := loadServeConfig(t.Context(), serveOptions{file: path, overrides: []string{"compute.gpu.max_replicas=2"}})
		require.EqualError(t, err, `invalid config `+path+`: compute.gpu.min_replicas: "1.5" is not a whole number`)
	})

	// Only the line that starts a problem goes: a value that names a line keeps it.
	t.Run("a value that names a line keeps it", func(t *testing.T) {
		path := writeConfigFile(t, "serve.yaml", text)
		_, err := loadServeConfig(t.Context(), serveOptions{file: path, overrides: []string{`compute.gpu.min_replicas="x line 5: y"`}})
		require.EqualError(t, err, `invalid config `+path+`: compute.gpu.min_replicas: "x line 5: y" is not a whole number`)

		_, err = loadServeConfig(t.Context(), serveOptions{ucModel: "a.b.c", endpoint: "ep", overrides: []string{`compute.gpu.min_replicas="x line 5: y"`}})
		assert.EqualError(t, err, `invalid config from --override: compute.gpu.min_replicas: "x line 5: y" is not a whole number`)
	})

	t.Run("overrides without a file drop the line", func(t *testing.T) {
		_, err := loadServeConfig(t.Context(), serveOptions{ucModel: "a.b.c", endpoint: "ep", overrides: []string{"compute.gpu.min_replicas=1.5"}})
		assert.EqualError(t, err, `invalid config from --override: compute.gpu.min_replicas: "1.5" is not a whole number`)
	})

	// An alias is left to the decoder, whose problems carry their own lines. Each problem
	// keeps one line in a file, and an override drops them all.
	aliased := "uc_model: main.models.qwen\nendpoint_name: qwen-chat\nmodel_version: &half 1.5\ncompute:\n  gpu:\n    min_replicas: *half\n    max_replicas: *half\n"

	t.Run("aliased numbers keep one line per problem in a file", func(t *testing.T) {
		path := writeConfigFile(t, "serve.yaml", aliased)
		_, err := loadServeConfig(t.Context(), serveOptions{file: path})
		require.EqualError(t, err, `invalid config `+path+`: yaml: construct errors: line 3: "1.5" is not a whole number; line 3: "1.5" is not a whole number`)
	})

	t.Run("aliased numbers drop every line with an override", func(t *testing.T) {
		path := writeConfigFile(t, "serve.yaml", aliased)
		_, err := loadServeConfig(t.Context(), serveOptions{file: path, overrides: []string{"endpoint_name=other"}})
		require.EqualError(t, err, `invalid config `+path+`: yaml: construct errors: "1.5" is not a whole number; "1.5" is not a whole number`)
	})
}

// assertNoGoTypeNames checks that a config error reads in customer words, not in the
// decoder's Go type names.
func assertNoGoTypeNames(t *testing.T, err error) {
	t.Helper()
	for _, leaked := range []string{"aircmd.", "[]string", "!!str", "cannot construct", "yaml: construct errors"} {
		assert.NotContains(t, err.Error(), leaked)
	}
}

// twoWholeNumbers has two whole-number fields, so a text can give the decoder two problems.
type twoWholeNumbers struct {
	A wholeNumber `yaml:"a"`
	B wholeNumber `yaml:"b"`
}

// TestDropLinesDecoderErrors checks that a decoder error is rebuilt from each problem's
// own message. The errors come from the decoder itself, so they are the text v4 emits.
func TestDropLinesDecoderErrors(t *testing.T) {
	tests := []struct {
		name string
		keep bool
		text string
		want string
	}{
		{
			name: "each problem's line goes, joined as v4 joins them",
			text: "a: 0.5\nb: 0.7\n",
			want: `invalid config k.yaml: yaml: construct errors: "0.5" is not a whole number; "0.7" is not a whole number`,
		},
		{
			name: "a value that holds the separator and a line keeps both",
			text: "a: \"1; line 2: 3\"\nb: 0.5\n",
			want: `invalid config k.yaml: yaml: construct errors: "1; line 2: 3" is not a whole number; "0.5" is not a whole number`,
		},
		{
			name: "a line inside a value stays",
			text: "a: \"x line 5: y\"\n",
			want: `invalid config k.yaml: yaml: construct errors: "x line 5: y" is not a whole number`,
		},
		{
			name: "lines stay when kept",
			keep: true,
			text: "a: 0.5\nb: 0.7\n",
			want: `invalid config k.yaml: yaml: construct errors: line 1: "0.5" is not a whole number; line 2: "0.7" is not a whole number`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeConfigReader[twoWholeNumbers](strings.NewReader(tt.text), "k.yaml")
			require.EqualError(t, dropLines(tt.keep, err), tt.want)
		})
	}
}

// TestDropLines checks that a check error loses only the line numbers that start its
// problems.
func TestDropLines(t *testing.T) {
	tests := []struct {
		name string
		keep bool
		err  string
		want string
	}{
		{
			name: "a check problem's line goes",
			err:  "invalid config k.yaml: line 1: title must be string",
			want: "invalid config k.yaml: title must be string",
		},
		{
			name: "each check problem's line goes",
			err:  "invalid config k.yaml:\n  line 1: title must be string\n  line 2: number: \"soon\" is not a whole number",
			want: "invalid config k.yaml:\n  title must be string\n  number: \"soon\" is not a whole number",
		},
		{
			name: "a line in a check problem's value stays",
			err:  `invalid config from --override: line 1: compute.gpu.min_replicas: "x line 5: y" is not a whole number`,
			want: `invalid config from --override: compute.gpu.min_replicas: "x line 5: y" is not a whole number`,
		},
		{
			name: "a separator in a check problem's value stays",
			err:  `invalid config k.yaml: line 1: compute.gpu.min_replicas: "x; line 5: y" is not a whole number`,
			want: `invalid config k.yaml: compute.gpu.min_replicas: "x; line 5: y" is not a whole number`,
		},
		{
			name: "lines stay when kept",
			keep: true,
			err:  "invalid config k.yaml: line 2: title must be string",
			want: "invalid config k.yaml: line 2: title must be string",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.EqualError(t, dropLines(tt.keep, errors.New(tt.err)), tt.want)
		})
	}
}

// TestSchemaLeavesHaveKindText checks that every field of the register and serve schemas
// has a kind, so a value of the wrong kind there is named in the words -h uses. A new
// bool or float field fails here until configKindText names its kind.
func TestSchemaLeavesHaveKindText(t *testing.T) {
	leaves := 0
	for _, schema := range []configField{registerSchema(), serveSchema()} {
		forEachLeaf(schema, func(leaf configField) {
			leaves++
			assert.NotEmpty(t, configKindText(indirectType(leaf.goType)), "%s has no kind text", leaf.path)
		})
	}
	require.NotZero(t, leaves, "the walk found no fields")
}

// forEachLeaf calls visit for each field under field that has no fields of its own.
func forEachLeaf(field configField, visit func(configField)) {
	if len(field.children) == 0 {
		visit(field)
		return
	}
	for _, child := range field.children {
		forEachLeaf(child, visit)
	}
}
