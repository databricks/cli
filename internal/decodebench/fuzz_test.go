package decodebench

import (
	"testing"

	"github.com/databricks/cli/internal/decodebench/inputs"
	"go.yaml.in/yaml/v4"
)

// FuzzDecoders is differential: every decoder must not panic and must agree
// with the reference on struct, side channel and diagnostics.
func FuzzDecoders(f *testing.F) {
	f.Add(inputs.Tiny())
	f.Add(inputs.Refs(2))
	f.Add(inputs.Large(1))
	for _, in := range inputs.Malformed() {
		f.Add(in.Data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return
		}
		want := dumpAll(Decoders[0], &doc)
		for _, dec := range Decoders[1:] {
			if got := dumpAll(dec, &doc); got != want {
				t.Fatalf("%s differs from %s:\n%s", dec.Name, Decoders[0].Name, firstDiff(want, got))
			}
		}
	})
}
