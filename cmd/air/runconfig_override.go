package aircmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/cmdio"
	"go.yaml.in/yaml/v4"
)

// This file implements the `--override KEY=VALUE` flag. Overrides are applied to
// the parsed YAML tree (not the typed runConfig) before re-decode, so one pipeline
// covers path existence, type coercion, and the semantic validate() rules while
// preserving source key order for training_config.yaml.

// parseOverrides parses --override KEY=VALUE arguments, preserving order.
func parseOverrides(overrides []string) ([]overrideEntry, error) {
	entries := make([]overrideEntry, 0, len(overrides))
	for _, item := range overrides {
		key, value, found := strings.Cut(item, "=")
		if !found {
			// --override is repeatable, so a config path meant for -f can be
			// swallowed here; point at the real fix.
			hint := ""
			if strings.HasSuffix(item, ".yaml") || strings.HasSuffix(item, ".yml") {
				hint = fmt.Sprintf("; %q looks like a config file — pass it with -f/--file", item)
			}
			return nil, fmt.Errorf("invalid --override %q: expected KEY=VALUE (e.g. compute.num_accelerators=32)%s", item, hint)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("invalid --override %q: empty key", item)
		}
		entries = append(entries, overrideEntry{path: key, raw: value})
	}
	return entries, nil
}

// overrideEntry is one parsed --override: its dotted path and the raw RHS string.
type overrideEntry struct {
	path string
	raw  string
	// shell is set by validateOverridePaths when the path names a shell command,
	// whose value applyOverrides keeps as written.
	shell bool
}

// validateOverridePaths checks every dotted path against a config schema
// before mutation, so an error names the exact --override key rather than the
// re-decode's Go-type language.
func validateOverridePaths(entries []overrideEntry, schema configField) error {
	for i, e := range entries {
		field, err := checkOverridePath(strings.Split(e.path, "."), schema, e.path)
		if err != nil {
			return err
		}
		entries[i].shell = field.shell
	}
	return nil
}

// checkOverridePath validates one dotted path against a resolved schema node and
// returns the field it names, which is empty for a key inside a free-form map.
// It shares configSchema()'s reflection walk with `-h config.<field>` but keeps
// the --override error voice, which names the offending flag.
func checkOverridePath(parts []string, node configField, fullPath string) (configField, error) {
	name := parts[0]
	child, ok := findConfigChild(node.children, name)
	if !ok {
		names := visibleConfigChildNames(node)
		return configField{}, fmt.Errorf("invalid --override %q: %q is not a known field; available fields are: %s",
			fullPath, name, strings.Join(names, ", "))
	}
	if len(parts) == 1 {
		return child, nil
	}
	// A free-form map's keys are user-defined, so any sub-path into it is valid.
	if child.freeForm {
		return configField{}, nil
	}
	if len(child.children) == 0 {
		return configField{}, fmt.Errorf("invalid --override %q: %q is not a nested object; cannot address sub-field %q",
			fullPath, name, strings.Join(parts[1:], "."))
	}
	return checkOverridePath(parts[1:], child, fullPath)
}

// applyOverrides walks each dotted path into the parsed YAML tree and sets the
// leaf to the RHS parsed as YAML, or for a shell command to the RHS as written (see
// commandOverrideNode). Intermediate maps are auto-created so
// an override can add a field the YAML omits; the later re-decode rejects paths
// absent from the schema. Changes are logged to stderr to keep JSON stdout clean.
func applyOverrides(ctx context.Context, document *yaml.Node, entries []overrideEntry) error {
	root := document
	if document.Kind == yaml.DocumentNode {
		root = document.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return errors.New("config must be a YAML mapping")
	}

	for _, e := range entries {
		value, err := parseOverrideNode(e.raw)
		if e.shell {
			value = commandOverrideNode(e.raw, value, err)
		} else if err != nil {
			return fmt.Errorf("invalid --override %q: cannot parse value %q: %w", e.path, e.raw, err)
		}

		parts := strings.Split(e.path, ".")
		current := root
		for _, part := range parts[:len(parts)-1] {
			next, index := mappingValue(current, part)
			if next == nil {
				next = newMappingNode()
				current.Content = append(current.Content, newStringNode(part), next)
			} else if next.Kind != yaml.MappingNode {
				next = newMappingNode()
				current.Content[index] = next
			}
			current = next
		}

		leaf := parts[len(parts)-1]
		oldNode, index := mappingValue(current, leaf)
		newValue, err := decodeYAMLNode(value)
		if err != nil {
			return fmt.Errorf("invalid --override %q: cannot decode value %q: %w", e.path, e.raw, err)
		}
		if oldNode != nil {
			oldValue, err := decodeYAMLNode(oldNode)
			if err != nil {
				return fmt.Errorf("invalid value at override path %q: %w", e.path, err)
			}
			current.Content[index] = value
			logOverride(ctx, fmt.Sprintf("Override: changing %s from %s to %s",
				e.path, formatOverrideLogValue(e.path, oldValue), formatOverrideLogValue(e.path, newValue)))
		} else {
			current.Content = append(current.Content, newStringNode(leaf), value)
			logOverride(ctx, fmt.Sprintf("Override: setting %s to %s", e.path, formatOverrideLogValue(e.path, newValue)))
		}
	}
	return nil
}

func parseOverrideNode(raw string) (*yaml.Node, error) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
	return document.Content[0], nil
}

// commandOverrideNode returns the value of a field that holds a shell command. A
// command is full of YAML syntax: " #" starts a comment, ": " makes a mapping, and
// a leading "#", "!", "&" or quote is a comment, a tag, an anchor or the start of
// a string that has to close. Read as YAML, such a command loses part of its text
// or is refused. So the parsed node is used only where YAML reads the same text: a
// quoted or block scalar, a plain scalar that differs at most in its white space,
// or an explicit null, which unsets the field. Anything else is the text as written.
func commandOverrideNode(raw string, parsed *yaml.Node, parseErr error) *yaml.Node {
	text := strings.TrimSpace(raw)
	if parseErr == nil && parsed.Kind == yaml.ScalarNode {
		const quotedOrBlock = yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
		switch {
		case parsed.Tag == "!!null":
			// A value that is only a comment parses as null too, and is text here.
			if text == "" || text == "~" || strings.EqualFold(text, "null") {
				return parsed
			}
		case parsed.Style&quotedOrBlock != 0, slices.Equal(strings.Fields(parsed.Value), strings.Fields(text)):
			return parsed
		}
	}
	return newStringNode(text)
}

func mappingValue(mapping *yaml.Node, key string) (*yaml.Node, int) {
	for i := 0; i < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1], i + 1
		}
	}
	return nil, -1
}

func newMappingNode() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
}

func newStringNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func decodeYAMLNode(node *yaml.Node) (any, error) {
	var value any
	if err := node.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

// Quote parameter strings so an override can distinguish a string from a number with the same text.
func formatOverrideLogValue(path string, value any) string {
	if text, ok := value.(string); ok && strings.HasPrefix(path, "parameters.") {
		return strconv.Quote(text)
	}
	return fmt.Sprint(value)
}

// logOverride writes to stderr only when a cmdIO is present; cmdio.LogString
// panics without one, as in non-command callers such as unit tests.
func logOverride(ctx context.Context, msg string) {
	if cmdio.HasIO(ctx) {
		cmdio.LogString(ctx, msg)
	}
}
