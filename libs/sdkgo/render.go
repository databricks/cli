package sdkgo

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"

	"github.com/databricks/cli/libs/cmdio"
)

// RawFields names, by their JSON names, the fields of an sdk-go message that hold raw
// JSON, such as the data of an agent-kit session item. A nil value names such a field,
// and a non-nil one a field that holds a message, or a list of messages, with raw fields
// of its own.
type RawFields map[string]RawFields

// Render renders v, an sdk-go message, as the legacy command renders the classic SDK's:
// with the keys of each object sorted, as cmdio.WithSortedKeys writes them, and the fields
// that raw names as the server sent them, since both SDKs hold those as raw JSON.
// WithSortedKeys would sort the keys inside them too and keep only the last value of a
// repeated key. It renders v as maps, so a text template sees JSON names, not Go fields.
func Render(ctx context.Context, v any, raw RawFields) error {
	out, err := keepRaw(v, raw)
	if err != nil {
		return err
	}
	return cmdio.Render(ctx, out)
}

// RenderSeq renders the messages of seq as cmdio.RenderSeq does, each as Render renders
// it.
func RenderSeq[T any](ctx context.Context, seq iter.Seq2[T, error], raw RawFields) error {
	return cmdio.RenderSeq(ctx, func(yield func(any, error) bool) {
		for item, err := range seq {
			var out any
			if err == nil {
				out, err = keepRaw(item, raw)
			}
			if !yield(out, err) || err != nil {
				return
			}
		}
	})
}

// keepRaw returns a value that encoding/json writes as Render prints v.
func keepRaw(v any, raw RawFields) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return sortKeysKeepingRaw(b, raw)
}

// sortKeysKeepingRaw returns data, the compact JSON of a message or of a list of
// messages, as keepRaw returns it: encoding/json writes a map's keys sorted and a
// json.RawMessage as it is.
func sortKeysKeepingRaw(data []byte, raw RawFields) (any, error) {
	if bytes.HasPrefix(data, []byte("[")) {
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return nil, err
		}
		out := make([]any, len(items))
		for i, item := range items {
			var err error
			out[i], err = sortKeysKeepingRaw(item, raw)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(fields))
	for name, value := range fields {
		inner, ok := raw[name]
		var err error
		switch {
		case !ok:
			out[name], err = decodeKeepingNumbers(value)
		case inner == nil:
			out[name] = value
		default:
			out[name], err = sortKeysKeepingRaw(value, inner)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// decodeKeepingNumbers decodes data into a value that encoding/json writes with the keys
// of each object sorted, as cmdio.WithSortedKeys decodes a message, and with each number
// as data writes it, such as an int64 above 2^53.
func decodeKeepingNumbers(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var v any
	err := decoder.Decode(&v)
	return v, err
}
