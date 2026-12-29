package aircmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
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

type runConfigLoadMode int

const (
	submitRunConfig runConfigLoadMode = iota
	sshRunConfig
	dryRunConfig
)

// loadRunConfigWithOverrides decodes a run YAML config, applies any --override
// KEY=VALUE entries to its ordered YAML tree, then re-decodes (with unknown keys
// rejected) and structurally validates the result. The serialized tree is kept
// for training_config.yaml, while validation may normalize the typed config used
// to submit the workload. ctx is used only to log applied overrides.
func loadRunConfigWithOverrides(ctx context.Context, path string, overrides []string) (*runConfig, error) {
	return loadRunConfigFor(ctx, path, overrides, submitRunConfig)
}

// loadSSHRunConfig is loadRunConfigWithOverrides for `air ssh`, whose config has no command.
func loadSSHRunConfig(ctx context.Context, path string, overrides []string) (*runConfig, error) {
	return loadRunConfigFor(ctx, path, overrides, sshRunConfig)
}

func loadRunConfigFor(ctx context.Context, path string, overrides []string, mode runConfigLoadMode) (*runConfig, error) {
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
	if mode == dryRunConfig {
		return finishDryRunConfigLoad(path, document, validationYAML, len(overrides) > 0)
	}
	return finishRunConfigLoad(path, document, validationYAML, mode == sshRunConfig)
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
	preserveExplicitCodeSourceNulls(document, cfg)
	if err := validateRunConfig(cfg, sshSession); err != nil {
		return nil, err
	}

	return finalizeRunConfig(path, document, cfg)
}

func preserveExplicitCodeSourceNulls(document *yaml.Node, cfg *runConfig) {
	// YAML decodes omitted and null pointers alike. Preserve explicit nulls so validation rejects them.
	if cfg.CodeSource != nil {
		if cfg.CodeSource.Type == nil && codeSourceFieldPresent(document, "type") {
			cfg.CodeSource.Type = new(string)
		}
		if cfg.CodeSource.LegacySnapshot == nil && codeSourceFieldPresent(document, "snapshot") {
			cfg.CodeSource.LegacySnapshot = &snapshotSourceConfig{}
		}
	}
}

func finalizeRunConfig(path string, document *yaml.Node, cfg *runConfig) (*runConfig, error) {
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
	return configProblemsError(path, unknownConfigFields(root, schema, schema.path, nil, command, "", nil))
}

// configProblemsError reports the problems with a config file, one per line when there are several.
func configProblemsError(path string, problems []string) error {
	switch len(problems) {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("invalid config %s: %s", path, problems[0])
	default:
		return fmt.Errorf("invalid config %s:\n  %s", path, strings.Join(problems, "\n  "))
	}
}

// checkConfigValueTypes rejects a value that doesn't fit its field: a scalar where a
// block or a list goes, or text where a whole number goes. The decoder reports these
// with Go type names; this names the field's path and what it takes. It runs after
// checkUnknownSchemaFields, so every key it meets is in the schema. validationYAML is
// the text the decoder reads and is parsed again here: marshaling an override's tree
// clears the tags that tell a scalar's type, and the lines match the decoder's.
func checkConfigValueTypes(path string, validationYAML []byte, schema configField) error {
	var document yaml.Node
	if err := yaml.Unmarshal(validationYAML, &document); err != nil {
		return fmt.Errorf("invalid config %s: %w", path, err)
	}
	root := document.Content[0]
	if isNullNode(root) {
		return nil
	}
	if root.Kind != yaml.MappingNode {
		return configProblemsError(path, []string{blockProblem(root, schema, schema.path)})
	}
	return configProblemsError(path, blockProblems(root, schema, nil))
}

// blockProblems describes each value in the block node that doesn't fit its field.
func blockProblems(node *yaml.Node, field configField, keys []string) []string {
	var problems []string
	eachConfigKey(node, field, keys, func(_, value *yaml.Node, child configField, found bool, keyPath []string) {
		// unknownConfigFields reports keys the schema doesn't define.
		if found {
			problems = append(problems, valueProblems(value, child, keyPath)...)
		}
	})
	return problems
}

// eachConfigKey calls visit for each key of the block node, skipping merge keys. found
// says whether the schema defines the key, and child is its field when it does. keyPath
// is the key's path from the root, given the block's keys.
func eachConfigKey(node *yaml.Node, field configField, keys []string, visit func(key, value *yaml.Node, child configField, found bool, keyPath []string)) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		// A merge key pulls in another mapping's keys; the decoder checks those.
		if key.Tag == "!!merge" {
			continue
		}
		child, found := findConfigChild(field.children, key.Value)
		visit(key, value, child, found, append(slices.Clone(keys), key.Value))
	}
}

// valueProblems describes why node, the value of the field at keys, doesn't fit field.
// An alias is left to the decoder, which expands it. A block is checked field by field,
// so an alias in one of its fields doesn't hide the others.
func valueProblems(node *yaml.Node, field configField, keys []string) []string {
	if node.Kind == yaml.AliasNode || isNullNode(node) {
		return nil
	}
	name := strings.Join(keys, ".")
	t := indirectType(field.goType)
	if len(field.children) > 0 && t.Kind() == reflect.Struct {
		if node.Kind != yaml.MappingNode {
			return []string{blockProblem(node, field, name)}
		}
		return blockProblems(node, field, keys)
	}
	// A scalar or a list of text holding an alias is left to the decoder too.
	if hasAlias(node) {
		return nil
	}
	// The decoder's own rules decide what a scalar or a list of text takes.
	if err := node.Decode(reflect.New(field.goType).Interface()); err == nil {
		return nil
	}
	kind := configKindText(t)
	if kind == "" {
		// A kind the schemas don't use: the decoder reports the value as it always has.
		return nil
	}
	if t.Kind() == reflect.Int && node.Kind == yaml.ScalarNode {
		return []string{numberProblem(node, name)}
	}
	return []string{fmt.Sprintf("line %d: %s must be %s", node.Line, name, kind)}
}

// numberProblem says why a scalar that isn't a whole number doesn't fit an integer
// field: it is quoted, out of range, or not whole. The range check reads the value,
// because a whole number too large for an int resolves as a float.
func numberProblem(node *yaml.Node, name string) string {
	var whole wholeNumber
	if (&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: node.Value}).Decode(&whole) == nil {
		// The advice is the decimal value: unquoted, 010 would be octal 8 in YAML.
		if n, err := strconv.ParseInt(node.Value, 10, 0); err == nil {
			return fmt.Sprintf("line %d: %s is quoted: write %d without quotes", node.Line, name, n)
		}
		return fmt.Sprintf("line %d: %s is quoted: write the number without quotes", node.Line, name)
	}
	if side := outOfRange(node.Value); side != "" {
		return fmt.Sprintf("line %d: %s is too %s for a whole number", node.Line, name, side)
	}
	return fmt.Sprintf("line %d: %s: %s is not a whole number", node.Line, name, echoed(node.Value))
}

// decimalRe matches a number written with a point or an exponent, such as 1e20.
var decimalRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
})

// outOfRange says whether a value is a whole number too large or too small for an int,
// as "large" or "small", and "" otherwise. An integer literal is checked exactly. A
// decimal, such as 1e20, is checked as a float, which can round a value just past the
// limit onto it.
func outOfRange(value string) string {
	if _, err := strconv.ParseInt(value, 10, 0); errors.Is(err, strconv.ErrRange) {
		if strings.HasPrefix(value, "-") {
			return "small"
		}
		return "large"
	}
	if !decimalRe().MatchString(value) {
		return ""
	}
	// The pattern rules out a syntax error, so the only error is ErrRange, which comes
	// with an infinity of the right sign.
	f, _ := strconv.ParseFloat(value, 64)
	if f != math.Trunc(f) {
		return ""
	}
	limit := math.Ldexp(1, strconv.IntSize-1)
	switch {
	case f >= limit:
		return "large"
	case f < -limit:
		return "small"
	}
	return ""
}

// echoed quotes a value for an error: its first 40 characters at most, with a newline
// shown as \n, so a long or multi-line value doesn't flood the message.
func echoed(value string) string {
	const limit = 40
	runes := []rune(value)
	if len(runes) <= limit {
		return strconv.Quote(value)
	}
	return strconv.Quote(string(runes[:limit])) + "..."
}

// blockProblem says that node should be a block, and lists the fields it may set.
func blockProblem(node *yaml.Node, field configField, name string) string {
	return fmt.Sprintf("line %d: %s must be a block with fields %s", node.Line, name, strings.Join(visibleConfigChildNames(field), ", "))
}

// configKindText says what a field of Go type t takes, in the words -h gives its type, or
// "" for a kind the register and serve schemas don't use: the decoder reports those.
func configKindText(t reflect.Type) string {
	_, named := configTypeNames[t]
	switch {
	case named, t.Kind() == reflect.String, t.Kind() == reflect.Int:
		return configTypeName(t)
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.String:
		return configTypeName(t)
	}
	return ""
}

// hasAlias reports whether node or anything under it is an alias.
func hasAlias(node *yaml.Node) bool {
	return node.Kind == yaml.AliasNode || slices.ContainsFunc(node.Content, hasAlias)
}

func isNullNode(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null"
}

// indirectType returns the type a pointer points to, or t itself.
func indirectType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// unknownConfigFields describes each key under node that field's schema does not
// define. helpPath is the nearest documented ancestor, since a hidden field and
// everything below it have no `-h config.<field>` page. Sequences add no path
// segment to the schema path. objectPath preserves indices for typo suppression.
//
// Aliases are never followed: one may point at its own ancestor, and the strict
// decode checks whatever they expand to.
func unknownConfigFields(node *yaml.Node, field configField, helpPath string, keys []string, command, objectPath string, explainedMissing map[string]bool) []string {
	// Only objects have schema-defined keys; free-form maps and leaves do not.
	if len(field.children) == 0 {
		return nil
	}
	var unknown []string
	switch node.Kind {
	case yaml.SequenceNode:
		// The decoder omits null sequence entries. An alias can resolve to
		// null, so avoid attributing missing fields by index in that case.
		if slices.ContainsFunc(node.Content, func(element *yaml.Node) bool { return element.Kind == yaml.AliasNode }) {
			explainedMissing = nil
		}
		index := 0
		for _, element := range node.Content {
			if isNullNode(element) {
				continue
			}
			if element.Kind == yaml.MappingNode {
				indexedPath := fmt.Sprintf("%s[%d]", objectPath, index)
				unknown = append(unknown, unknownConfigFields(element, field, helpPath, keys, command, indexedPath, explainedMissing)...)
			}
			index++
		}
	case yaml.MappingNode:
		if objectPath != "" {
			objectPath += "."
		}
		merge, _ := mappingValue(node, "<<")
		eachConfigKey(node, field, keys, func(key, value *yaml.Node, child configField, found bool, keyPath []string) {
			if !found {
				msg := fmt.Sprintf("line %d: unknown field %q", key.Line, strings.Join(keyPath, "."))
				if suggestion, ok := suggestConfigField(key.Value, visibleConfigChildNames(field), command); ok {
					msg += fmt.Sprintf("; did you mean %q? Run", suggestion)
					if explainedMissing != nil && merge == nil {
						if suggested, _ := mappingValue(node, suggestion); suggested == nil {
							explainedMissing[objectPath+suggestion] = true
						}
					}
				} else {
					msg += "; run"
				}
				unknown = append(unknown, fmt.Sprintf("%s \"%s -h %s\" for the list of fields", msg, command, helpPath))
				return
			}
			childHelpPath := helpPath
			if helpPath == field.path && !child.hidden {
				childHelpPath = child.path
			}
			unknown = append(unknown, unknownConfigFields(value, child, childHelpPath, keyPath, command, objectPath+key.Value, explainedMissing)...)
		})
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
