package resourcemutator

import (
	"testing"

	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/stretchr/testify/require"
)

// BenchmarkApplyResourceDefaults applies the resource defaults to a bundle with 1000 jobs.
func BenchmarkApplyResourceDefaults(b *testing.B) {
	for b.Loop() {
		b.StopTimer()
		myBundle := bundletest.Bundle(b, 1000)
		b.StartTimer()
		require.NoError(b, applyResourceDefaults(myBundle))
	}
}
