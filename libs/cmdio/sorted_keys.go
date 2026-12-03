package cmdio

import (
	"bytes"
	"context"
	"encoding/json"
)

type sortedKeysKeyType struct{}

// WithSortedKeys makes Render and RenderIterator write the keys of each JSON object in
// sorted order, as the classic Go SDK writes its messages: its marshal.Marshal turns a
// message into a map, which encoding/json writes in key order. It is for values whose own
// JSON has another order, such as the messages of the modular Go SDK, which follow the
// order of the proto fields.
func WithSortedKeys(ctx context.Context) context.Context {
	return context.WithValue(ctx, sortedKeysKeyType{}, true)
}

// sortedKeys returns v as WithSortedKeys renders it: a value that encoding/json writes
// with
// the keys of each object in sorted order, and with each number as v's JSON writes it. It
// returns v itself when ctx has no WithSortedKeys.
func sortedKeys(ctx context.Context, v any) (any, error) {
	if sorted, _ := ctx.Value(sortedKeysKeyType{}).(bool); !sorted {
		return v, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	var out any
	err = decoder.Decode(&out)
	return out, err
}
