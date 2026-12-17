package aircmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"
)

// decodeRunConfigReader decodes and unknown-key-checks a run YAML from r. path is
// used only for error messages.
func decodeRunConfigReader(r io.Reader, path string) (*runConfig, error) {
	return decodeConfigReader[runConfig](r, path)
}

// decodeConfigReader decodes and unknown-key-checks a YAML config from r into a
// T. path is used only for error messages.
func decodeConfigReader[T any](r io.Reader, path string) (*T, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)

	var cfg T
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("config %s is empty", path)
		}
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return &cfg, nil
}

// validateRunConfig runs structural validation over a decoded config. sshSession validates it for
// `air ssh`, which starts no command.
func validateRunConfig(cfg *runConfig, sshSession bool) error {
	return cfg.validateFor(sshSession)
}

// loadRunConfig decodes and structurally validates a run YAML config file.
// The `_bases_` composition feature is not yet supported and is rejected as an
// unknown field.
func loadRunConfig(path string) (*runConfig, error) {
	document, raw, err := readNonEmptyRunConfig(path)
	if err != nil {
		return nil, err
	}
	return finishRunConfigLoad(path, document, raw, false)
}

// readNonEmptyRunConfig reads a run YAML config file and rejects an empty one.
func readNonEmptyRunConfig(path string) (*yaml.Node, []byte, error) {
	document, raw, err := readRunConfigDocument(path, false)
	if err != nil {
		return nil, nil, err
	}
	if len(document.Content) == 0 {
		return nil, nil, fmt.Errorf("config %s is empty", path)
	}
	return document, raw, nil
}

// loadRunConfigWithOverrides decodes a run YAML config, applies any --override
// KEY=VALUE entries to its ordered YAML tree, then re-decodes (with unknown keys
// rejected) and structurally validates the result. The serialized tree is kept
// for training_config.yaml, while validation may normalize the typed config used
// to submit the workload. ctx is used only to log applied overrides.
func loadRunConfigWithOverrides(ctx context.Context, path string, overrides []string) (*runConfig, error) {
	return loadRunConfigFor(ctx, path, overrides, false)
}

// loadSSHRunConfig is loadRunConfigWithOverrides for `air ssh`, whose config has no command.
func loadSSHRunConfig(ctx context.Context, path string, overrides []string) (*runConfig, error) {
	return loadRunConfigFor(ctx, path, overrides, true)
}

func loadRunConfigFor(ctx context.Context, path string, overrides []string, sshSession bool) (*runConfig, error) {
	var document *yaml.Node
	var validationYAML []byte
	var err error
	if len(overrides) == 0 {
		document, validationYAML, err = readNonEmptyRunConfig(path)
	} else {
		document, validationYAML, err = readConfigWithOverrides(ctx, path, overrides, configSchema(), false)
	}
	if err != nil {
		return nil, err
	}
	return finishRunConfigLoad(path, document, validationYAML, sshSession)
}

// readConfigWithOverrides reads a YAML config and applies --override KEY=VALUE
// entries, checked against schema, to its ordered YAML tree. It returns the tree
// and its serialization, which the caller decodes with unknown keys rejected.
// ctx is used only to log applied overrides.
func readConfigWithOverrides(ctx context.Context, path string, overrides []string, schema configField, tabHint bool) (*yaml.Node, []byte, error) {
	entries, err := parseOverrides(overrides)
	if err != nil {
		return nil, nil, err
	}
	if err := validateOverridePaths(entries, schema); err != nil {
		return nil, nil, err
	}
	document, _, err := readRunConfigDocument(path, tabHint)
	if err != nil {
		return nil, nil, err
	}
	if len(document.Content) == 0 {
		document.Kind = yaml.DocumentNode
		document.Content = []*yaml.Node{newMappingNode()}
	}
	if err := applyOverrides(ctx, document, entries); err != nil {
		return nil, nil, err
	}
	validationYAML, err := yaml.Marshal(document)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to serialize config %s: %w", path, err)
	}
	return document, validationYAML, nil
}

// readRunConfigDocument parses the config at path. tabHint adds the hint about tabs
// to a syntax error; only register and serve ask for it, so air run keeps its message.
func readRunConfigDocument(path string, tabHint bool) (*yaml.Node, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(raw, &document); err != nil {
		return nil, nil, yamlSyntaxError(path, raw, err, tabHint)
	}
	return &document, raw, nil
}

// yamlSyntaxError reports a YAML syntax error in the config at path, with the parser's
// words. A tab that indents a line is a scanner error the parser stops on, and YAML
// takes spaces for indentation only, so that case also says how to fix it. A tab
// elsewhere on the line, or inside a flow collection where it is legal, gets no hint.
func yamlSyntaxError(path string, raw []byte, err error, tabHint bool) error {
	if loadErr, ok := errors.AsType[*yaml.LoadError](err); tabHint && ok && loadErr.Stage == yaml.ScannerStage && stopsOnIndentTab(raw, loadErr.Mark) {
		return fmt.Errorf("invalid config %s: %w; a tab can't indent YAML, use spaces", path, err)
	}
	return fmt.Errorf("invalid config %s: %w", path, err)
}

// stopsOnIndentTab reports whether the parser stopped on a tab in the indentation of
// the line its mark names.
func stopsOnIndentTab(raw []byte, mark yaml.Mark) bool {
	lines := strings.Split(string(raw), "\n")
	if mark.Line < 1 || mark.Line > len(lines) {
		return false
	}
	text := lines[mark.Line-1]
	indent := len(text) - len(strings.TrimLeft(text, " \t"))
	return mark.Column >= 1 && mark.Column <= indent && text[mark.Column-1] == '\t'
}

func finishRunConfigLoad(path string, document *yaml.Node, validationYAML []byte, sshSession bool) (*runConfig, error) {
	if err := checkUnknownConfigFields(path, document.Content[0]); err != nil {
		return nil, err
	}
	// Validate before stripping comments so YAML errors retain source line numbers.
	cfg, err := decodeRunConfigReader(bytes.NewReader(validationYAML), path)
	if err != nil {
		return nil, err
	}
	// YAML decodes omitted and null pointers alike. Preserve explicit nulls so validation rejects them.
	if cfg.CodeSource != nil {
		if cfg.CodeSource.Type == nil && codeSourceFieldPresent(document, "type") {
			cfg.CodeSource.Type = new(string)
		}
		if cfg.CodeSource.LegacySnapshot == nil && codeSourceFieldPresent(document, "snapshot") {
			cfg.CodeSource.LegacySnapshot = &snapshotSourceConfig{}
		}
	}
	if err := validateRunConfig(cfg, sshSession); err != nil {
		return nil, err
	}

	stripYAMLComments(document)
	artifactYAML, err := yaml.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize config %s: %w", path, err)
	}
	cfg.artifactYAML = artifactYAML
	return cfg, nil
}

// checkUnknownConfigFields rejects keys absent from the run config schema. The
// strict decode that follows rejects them too, but its error names the Go struct
// rather than the field's path and offers no suggestion.
func checkUnknownConfigFields(path string, root *yaml.Node) error {
	return checkUnknownSchemaFields(path, root, configSchema(), runCommandPath)
}

// checkUnknownSchemaFields rejects keys absent from schema, as
// checkUnknownConfigFields does for the run config. command is the command whose
// -h lists schema's fields.
func checkUnknownSchemaFields(path string, root *yaml.Node, schema configField, command string) error {
	unknown := unknownConfigFields(root, schema, schema.path, nil, command)
	switch len(unknown) {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("invalid config %s: %s", path, unknown[0])
	default:
		return fmt.Errorf("invalid config %s:\n  %s", path, strings.Join(unknown, "\n  "))
	}
}

// unknownConfigFields describes each key under node that field's schema does not
// define. helpPath is the nearest documented ancestor, since a hidden field and
// everything below it have no `-h config.<field>` page. Sequences add no path
// segment, matching how the schema addresses list elements.
//
// Aliases are never followed: one may point at its own ancestor, and the strict
// decode checks whatever they expand to.
func unknownConfigFields(node *yaml.Node, field configField, helpPath string, keys []string, command string) []string {
	// Only objects have schema-defined keys; free-form maps and leaves do not.
	if len(field.children) == 0 {
		return nil
	}
	var unknown []string
	switch node.Kind {
	case yaml.SequenceNode:
		for _, element := range node.Content {
			if element.Kind == yaml.MappingNode {
				unknown = append(unknown, unknownConfigFields(element, field, helpPath, keys, command)...)
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			// A merge key pulls in another mapping's keys; the strict decode checks those.
			if key.Tag == "!!merge" {
				continue
			}
			keyPath := append(slices.Clone(keys), key.Value)
			child, ok := findConfigChild(field.children, key.Value)
			if !ok {
				msg := fmt.Sprintf("line %d: unknown field %q", key.Line, strings.Join(keyPath, "."))
				if suggestion, ok := suggestConfigField(key.Value, visibleConfigChildNames(field), command); ok {
					msg += fmt.Sprintf("; did you mean %q? Run", suggestion)
				} else {
					msg += "; run"
				}
				unknown = append(unknown, fmt.Sprintf("%s \"%s -h %s\" for the list of fields", msg, command, helpPath))
				continue
			}
			childHelpPath := helpPath
			if helpPath == field.path && !child.hidden {
				childHelpPath = child.path
			}
			unknown = append(unknown, unknownConfigFields(value, child, childHelpPath, keyPath, command)...)
		}
	default:
		// Scalars hold no keys, and aliases are left to the decoder.
	}
	return unknown
}

// suggestConfigField suggests the field an unknown key was meant to be: the nearest
// by edit distance, as closestConfigField picks it, or, for register and serve, the
// one field whose "_" parts hold the key's parts in a row.
func suggestConfigField(name string, candidates []string, command string) (string, bool) {
	suggestion, ok := closestConfigField(name, candidates)
	// Only register and serve get the part match: on air run it would point env at
	// env_variables, which is not what env usually means there.
	if ok || (command != registerCommandPath && command != serveCommandPath) {
		return suggestion, ok
	}
	return partFieldMatch(name, candidates)
}

// partFieldMatch returns the only candidate whose "_" parts contain name's parts in a
// row. When several match, as model matches uc_model and model_version in serve, it
// suggests none, since any of them could be meant.
func partFieldMatch(name string, candidates []string) (string, bool) {
	var matches []string
	for _, c := range candidates {
		// Wrapped in "_", a match is whole parts in a row.
		if strings.Contains("_"+c+"_", "_"+name+"_") {
			matches = append(matches, c)
		}
	}
	if len(matches) != 1 {
		return "", false
	}
	return matches[0], true
}

func codeSourceFieldPresent(document *yaml.Node, field string) bool {
	codeSource, _ := mappingValue(document.Content[0], "code_source")
	if codeSource == nil || codeSource.Kind != yaml.MappingNode {
		return false
	}
	fieldNode, _ := mappingValue(codeSource, field)
	return fieldNode != nil
}

func stripYAMLComments(node *yaml.Node) {
	node.HeadComment = ""
	node.LineComment = ""
	node.FootComment = ""
	for _, child := range node.Content {
		stripYAMLComments(child)
	}
}

var runtimeVersionRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[0-9]+$`) })

const databricksAIPrefix = "databricks_ai_v"

func validateRuntimeVersion(version, source string) (string, error) {
	normalized := strings.ToLower(version)
	numeric := normalized
	usesDatabricksAI := strings.HasPrefix(normalized, databricksAIPrefix)
	if usesDatabricksAI {
		numeric = strings.TrimPrefix(normalized, databricksAIPrefix)
	}
	if !runtimeVersionRe().MatchString(numeric) {
		return "", fmt.Errorf("unsupported client image version %q in %s: version must be an integer, optionally prefixed with databricks_ai_v", version, source)
	}
	if !usesDatabricksAI {
		return numeric, nil
	}
	major, err := strconv.Atoi(numeric)
	if err != nil {
		return "", fmt.Errorf("failed to parse client image version %q in %s: %w", version, source, err)
	}
	if major < 5 {
		return "", fmt.Errorf("databricks_ai_v in %s requires AI Runtime version 5 or higher, got %q", source, version)
	}
	return databricksAIPrefix + numeric, nil
}
