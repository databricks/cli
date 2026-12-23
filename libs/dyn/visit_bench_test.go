package dyn_test

import (
	"fmt"
	"testing"

	"github.com/databricks/cli/libs/dyn"
)

// missingKeyFixture returns a 20-key map and a path to a key it lacks. The key
// has the same length as the map's keys, so every key is scored for suggestions.
func missingKeyFixture() (dyn.Value, dyn.Path) {
	m := make(map[string]dyn.Value)
	for i := range 20 {
		m[fmt.Sprintf("resource_key_%02d", i)] = dyn.V(i)
	}
	return dyn.V(m), dyn.NewPath(dyn.Key("resource_key_xx"))
}

// BenchmarkGetByPathMissingKey measures a lookup of a key that is absent, as in
// MapByPattern over optional fields, where callers discard the error.
func BenchmarkGetByPathMissingKey(b *testing.B) {
	v, p := missingKeyFixture()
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
	v, p := missingKeyFixture()
	b.ReportAllocs()
	for b.Loop() {
		_, err := dyn.GetByPath(v, p)
		if !dyn.IsNoSuchKeyError(err) {
			b.Fatal(err)
		}
		_ = err.Error()
	}
}
