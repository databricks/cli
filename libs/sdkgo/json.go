package sdkgo

import (
	"bytes"
	"encoding/json"
	"fmt"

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
// fields of v's messages that the input doesn't set, but it takes a list, a map or a
// Struct from the input whole.
//
// urlFields are the fields of v that the request sends in its path or query. The
// classic request tags them `json:"-"`, so Unmarshal warns about each one in the input
// as an unknown field and leaves it out, and so does UnmarshalJSONFlag.
func UnmarshalJSONFlag(f *flags.JsonFlag, v Message, m *Mapping, schema string, urlFields ...string) diag.Diagnostics {
	raw, err := f.Raw()
	if err != nil {
		return diag.FromErr(err)
	}
	if raw == nil {
		return nil
	}

	dv, err := jsonloader.LoadJSON(raw, f.Source())
	if err != nil {
		return diag.FromErr(err)
	}

	nv, diags := normalizeMessage(m, schema, dv, urlFields)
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

// mergeMessage sets src over dst, the JSON of the message schema in m. A message
// merges field by field, as Unmarshal does, since flags set fields of the request and
// of its body message before the input. Any other value, such as a list, a map or a
// Struct, replaces dst: no flag or argument sets one before the input. src holds only
// the fields that the normalization kept.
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
		f := fields[k]
		if f.Type == JSONTypeObject && f.Ref != "" {
			d[k] = mergeMessage(m, f.Ref, d[k], v)
		} else {
			d[k] = v
		}
	}
	return d
}
