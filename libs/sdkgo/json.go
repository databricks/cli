package sdkgo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/flags"
)

// Message is a message of sdk-go, which has its own JSON methods.
type Message interface {
	json.Marshaler
	json.Unmarshaler
}

// UnmarshalJSONFlag is flags.JsonFlag.Unmarshal for a request of sdk-go. It normalizes
// the flag's JSON against schema, v's key in m.Schemas, with the same conversions and
// diagnostics, and decodes it with v's UnmarshalJSON. Like Unmarshal, it keeps the
// fields of v that the input doesn't set.
func UnmarshalJSONFlag(f *flags.JsonFlag, v Message, m *Mapping, schema string) diag.Diagnostics {
	// Validate returns the error that Unmarshal gives for a failed read of "@-" or
	// malformed JSON.
	if err := f.Validate(); err != nil {
		return diag.FromErr(err)
	}
	raw := f.Raw()
	if raw == nil {
		return nil
	}

	dv, err := jsonloader.LoadJSON(raw, f.Source())
	if err != nil {
		return diag.FromErr(err)
	}

	nv, diags := normalizeMessage(m, schema, dv)
	if diags.HasError() {
		return diags
	}

	if !nv.IsValid() {
		return diags.Append(diag.Diagnostic{
			Severity: diag.Error,
			Summary:  "Invalid command input",
			Detail:   fmt.Sprintf("expected JSON object, received %s", dv.Kind()),
		})
	}

	// Unmarshal leaves v as it is for a null input.
	if nv.Kind() == dyn.KindNil {
		return diags
	}

	// UnmarshalJSON replaces all of v, so set the input over v's own JSON first.
	current, err := v.MarshalJSON()
	if err != nil {
		return diags.Extend(diag.FromErr(err))
	}
	decoder := json.NewDecoder(bytes.NewReader(current))
	// Keep int64 values above 2^53 exact.
	decoder.UseNumber()
	var currentValue any
	err = decoder.Decode(&currentValue)
	if err != nil {
		return diags.Extend(diag.FromErr(err))
	}

	data, err := json.Marshal(mergeMessage(m, schema, currentValue, nv.AsAny()))
	if err != nil {
		return diags.Extend(diag.FromErr(err))
	}

	err = v.UnmarshalJSON(data)
	if err != nil {
		return diags.Extend(diag.FromErr(err))
	}

	return diags
}

// mergeMessage sets src over dst, the JSON of the message schema in m, the way
// encoding/json decodes into an existing value, which is what Unmarshal does: a message
// merges field by field, a map merges key by key and replaces each value, a list decodes
// each element into the one at its index, and any other value replaces dst. src holds
// only the fields that the normalization kept.
func mergeMessage(m *Mapping, schema string, dst, src any) any {
	d, ok := dst.(map[string]any)
	if !ok {
		return src
	}
	s, ok := src.(map[string]any)
	if !ok {
		return src
	}
	fields := m.Schemas[schema].Fields
	for k, v := range s {
		d[k] = mergeField(m, fields[k], d[k], v)
	}
	return d
}

func mergeField(m *Mapping, f *Field, dst, src any) any {
	switch f.Type {
	case JSONTypeObject:
		return mergeObject(m, f.Ref, dst, src)
	case JSONTypeMap:
		return mergeMap(dst, src)
	case JSONTypeArray:
		if f.Items != JSONTypeObject {
			return src
		}
		d, ok := dst.([]any)
		if !ok {
			return src
		}
		s, ok := src.([]any)
		if !ok {
			return src
		}
		for i := range s {
			if i >= len(d) {
				break
			}
			// encoding/json decodes a null into the existing element, which leaves a
			// message as it is and sets a Struct, which is a Go map, to nil.
			if s[i] == nil && f.Ref != "" {
				s[i] = d[i]
				continue
			}
			s[i] = mergeObject(m, f.Ref, d[i], s[i])
		}
		return s
	default:
		return src
	}
}

// mergeObject merges an object: a message when ref names its schema, and a Struct,
// which is a Go map, when ref is empty.
func mergeObject(m *Mapping, ref string, dst, src any) any {
	if ref == "" {
		return mergeMap(dst, src)
	}
	return mergeMessage(m, ref, dst, src)
}

func mergeMap(dst, src any) any {
	d, ok := dst.(map[string]any)
	if !ok {
		return src
	}
	s, ok := src.(map[string]any)
	if !ok {
		return src
	}
	maps.Copy(d, s)
	return d
}
