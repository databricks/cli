package configsync

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tailscale/hujson"
	"go.yaml.in/yaml/v4"
)

// encodeJSON writes a patched .json configuration file as JSON. The patcher edits the
// file as YAML, whose encoder would write block YAML into it. Only the values that
// changed are replaced in the original, so everything else keeps its formatting, and
// converting the node tree keeps untouched numbers exactly as written.
func encodeJSON(original []byte, doc *yaml.Node) ([]byte, error) {
	updated, err := jsonFromYAMLNode(doc)
	if err != nil {
		return nil, err
	}
	value, err := hujson.Parse(original)
	if err != nil {
		// The YAML loader also reads files that are not JSON, such as ones with
		// YAML comments. Rewriting those whole would drop their comments and layout.
		return nil, fmt.Errorf("the file is not JSON, so it cannot be updated in place: %w", err)
	}
	// Both members of a name take the one value YAML keeps, so saving would change one.
	if name, ok := duplicateMember(value); ok {
		return nil, fmt.Errorf("the file has the key %q twice in one object, so it cannot be updated in place", name)
	}
	if err := mergeJSON(&value, updated, ""); err != nil {
		return nil, err
	}
	out := value.Pack()
	// Values written anew break lines with \n, so a file that uses only \r\n would mix them.
	crlf := []byte("\r\n")
	if n := bytes.Count(original, crlf); n > 0 && n == bytes.Count(original, []byte("\n")) {
		out = bytes.ReplaceAll(bytes.ReplaceAll(out, crlf, []byte("\n")), []byte("\n"), crlf)
	}
	return out, nil
}

func duplicateMember(v hujson.Value) (string, bool) {
	switch v := v.Value.(type) {
	case *hujson.Object:
		seen := map[string]bool{}
		for _, member := range v.Members {
			name := memberName(member)
			if seen[name] {
				return name, true
			}
			seen[name] = true
			if name, ok := duplicateMember(member.Value); ok {
				return name, true
			}
		}
	case *hujson.Array:
		for _, element := range v.Elements {
			if name, ok := duplicateMember(element); ok {
				return name, true
			}
		}
	}
	return "", false
}

// mergeJSON replaces what differs in dst with src. indent is the indentation of the
// line dst starts on, for the values it writes anew.
func mergeJSON(dst *hujson.Value, src hujson.Value, indent string) error {
	switch d := dst.Value.(type) {
	case *hujson.Object:
		if s, ok := src.Value.(*hujson.Object); ok {
			return mergeJSONObject(d, s, indent)
		}
	case *hujson.Array:
		if s, ok := src.Value.(*hujson.Array); ok && len(d.Elements) == len(s.Elements) {
			for i := range d.Elements {
				if err := mergeJSON(&d.Elements[i], s.Elements[i], lineIndent(d.Elements[i].BeforeExtra, indent+"  ")); err != nil {
					return err
				}
			}
			return nil
		}
	case hujson.Literal:
		if s, ok := src.Value.(hujson.Literal); ok && sameJSONLiteral(d, s) {
			return nil
		}
	}
	value, err := formatJSONValue(src, indent)
	if err != nil {
		return err
	}
	dst.Value = value
	return nil
}

func mergeJSONObject(dst, src *hujson.Object, indent string) error {
	updated := make(map[string]hujson.Value, len(src.Members))
	for _, member := range src.Members {
		updated[memberName(member)] = member.Value
	}

	var members []hujson.ObjectMember
	kept := map[string]bool{}
	for _, member := range dst.Members {
		name := memberName(member)
		value, ok := updated[name]
		if !ok {
			continue
		}
		kept[name] = true
		if err := mergeJSON(&member.Value, value, lineIndent(member.Name.BeforeExtra, indent+"  ")); err != nil {
			return err
		}
		members = append(members, member)
	}
	changed := len(members) != len(dst.Members)

	for _, member := range src.Members {
		if kept[memberName(member)] {
			continue
		}
		changed = true
		// Lay a new member out like the last one, or on its own line in an empty object.
		nameBefore, valueBefore := hujson.Extra("\n"+indent+"  "), hujson.Extra(" ")
		if len(members) > 0 {
			last := members[len(members)-1]
			nameBefore = bytes.Clone(last.Name.BeforeExtra)
			if !bytes.Contains(nameBefore, []byte("\n")) {
				nameBefore = hujson.Extra(" ")
			}
			valueBefore = bytes.Clone(last.Value.BeforeExtra)
		} else {
			dst.AfterExtra = hujson.Extra("\n" + indent)
		}
		value, err := formatJSONValue(member.Value, lineIndent(nameBefore, indent+"  "))
		if err != nil {
			return err
		}
		members = append(members, hujson.ObjectMember{
			Name:  hujson.Value{BeforeExtra: nameBefore, Value: member.Name.Value},
			Value: hujson.Value{BeforeExtra: valueBefore, Value: value},
		})
	}

	// The last member's AfterExtra makes a trailing comma, which JSON does not allow.
	if changed && len(members) > 0 {
		members[len(members)-1].Value.AfterExtra = nil
	}
	dst.Members = members
	return nil
}

func memberName(member hujson.ObjectMember) string {
	if name, ok := member.Name.Value.(hujson.Literal); ok {
		return name.String()
	}
	return ""
}

// sameJSONLiteral compares two literals by value, so that a string written with other
// escapes in the original is left as it is, and so is a number YAML cannot read as
// one, such as 1e400, which it reads as a string of the same text.
func sameJSONLiteral(a, b hujson.Literal) bool {
	return bytes.Equal(a, b) ||
		(a.Kind() == '"' && b.Kind() == '"' && a.String() == b.String()) ||
		(a.Kind() == '0' && b.Kind() == '"' && string(a) == b.String())
}

// lineIndent returns the indentation that extra leaves on its last line, or fallback
// when extra has no line break.
func lineIndent(extra hujson.Extra, fallback string) string {
	_, after, ok := bytes.CutLast(extra, []byte{'\n'})
	if !ok {
		return fallback
	}
	line := after
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// formatJSONValue formats a value written anew, indented to continue a line that starts
// with indent.
func formatJSONValue(v hujson.Value, indent string) (hujson.ValueTrimmed, error) {
	formatted, err := indentJSON(v.Pack(), indent)
	if err != nil {
		return nil, err
	}
	parsed, err := hujson.Parse(formatted)
	if err != nil {
		return nil, err
	}
	return parsed.Value, nil
}

func indentJSON(b []byte, prefix string) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, b, prefix, "  "); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func jsonFromYAMLNode(n *yaml.Node) (hujson.Value, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return hujson.Value{}, fmt.Errorf("expected one document, found %d", len(n.Content))
		}
		return jsonFromYAMLNode(n.Content[0])
	case yaml.SequenceNode:
		array := &hujson.Array{}
		for _, child := range n.Content {
			value, err := jsonFromYAMLNode(child)
			if err != nil {
				return hujson.Value{}, err
			}
			array.Elements = append(array.Elements, value)
		}
		return hujson.Value{Value: array}, nil
	case yaml.MappingNode:
		object := &hujson.Object{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			value, err := jsonFromYAMLNode(n.Content[i+1])
			if err != nil {
				return hujson.Value{}, err
			}
			// JSON object keys are strings, whatever type YAML resolves the key to.
			name := hujson.Value{Value: hujson.String(n.Content[i].Value)}
			object.Members = append(object.Members, hujson.ObjectMember{Name: name, Value: value})
		}
		return hujson.Value{Value: object}, nil
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str", "!!timestamp":
			return hujson.Value{Value: hujson.String(n.Value)}, nil
		case "!!null":
			return hujson.Value{Value: hujson.Literal("null")}, nil
		case "!!bool":
			return hujson.Value{Value: hujson.Bool(strings.EqualFold(n.Value, "true"))}, nil
		case "!!int", "!!float":
			if json.Valid([]byte(n.Value)) {
				return hujson.Value{Value: hujson.Literal(n.Value)}, nil
			}
		}
		return hujson.Value{}, fmt.Errorf("cannot write the YAML value %q with tag %s as JSON", n.Value, n.ShortTag())
	case yaml.AliasNode, yaml.StreamNode:
	}
	return hujson.Value{}, fmt.Errorf("cannot write a YAML node of kind %v as JSON", n.Kind)
}
