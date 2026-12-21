package dyn_test

import (
	"fmt"
	"testing"

	"github.com/databricks/cli/libs/dyn"
)

// BenchmarkGetByPathMissingKey measures a lookup of a key that is absent, as in
// MapByPattern over optional fields, where callers discard the error.
func BenchmarkGetByPathMissingKey(b *testing.B) {
	m := make(map[string]dyn.Value)
	for i := range 20 {
		m[fmt.Sprintf("resource_key_%02d", i)] = dyn.V(i)
	}
	v := dyn.V(m)
	p := dyn.NewPath(dyn.Key("resource_key_xx"))

	b.ReportAllocs()
	for b.Loop() {
		_, err := dyn.GetByPath(v, p)
		if !dyn.IsNoSuchKeyError(err) {
			b.Fatal(err)
		}
	}
}

// BenchmarkMissingKeyError measures rendering the error, which computes the
// "did you mean" suggestions.
func BenchmarkMissingKeyError(b *testing.B) {
	m := make(map[string]dyn.Value)
	for i := range 20 {
		m[fmt.Sprintf("resource_key_%02d", i)] = dyn.V(i)
	}
	v := dyn.V(m)
	p := dyn.NewPath(dyn.Key("resource_key_xx"))

	b.ReportAllocs()
	for b.Loop() {
		_, err := dyn.GetByPath(v, p)
		_ = err.Error()
	}
}
