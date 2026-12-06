package bundletest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/require"
)

// The benchmarks below run one mutator (or loading) on a bundle with 1000 jobs. They
// only use APIs that also exist in the libs/dyn implementation, so the same file can
// be run there to compare components one by one.

const componentJobs = 1000

func benchmarkMutator(b *testing.B, m bundle.Mutator) {
	benchmarkMutatorOn(b, Bundle(b, componentJobs), m)
}

// benchmarkMutatorWithReference is [benchmarkMutator] on a bundle where one job holds a
// reference in a field that is not a string (an integer). Having any reference must not
// make the mutator slower on the other jobs.
func benchmarkMutatorWithReference(b *testing.B, m bundle.Mutator) {
	myBundle := Bundle(b, componentJobs)
	path := structpath.NewPath(nil, "resources", "jobs", "0", "max_concurrent_runs")
	require.NoError(b, myBundle.Config.SetReference(path, "${var.max_runs}"))
	benchmarkMutatorOn(b, myBundle, m)
}

func benchmarkMutatorOn(b *testing.B, myBundle *bundle.Bundle, m bundle.Mutator) {
	myBundle.BundleRootPath = b.TempDir()
	myBundle.SyncRootPath = myBundle.BundleRootPath
	for b.Loop() {
		bundle.Apply(b.Context(), myBundle, m)
	}
}

// BenchmarkComponentNoop measures the cost bundle.Apply adds around every mutator, so
// it can be subtracted from the other results.
func BenchmarkComponentNoop(b *testing.B) {
	myBundle := Bundle(b, componentJobs)
	for b.Loop() {
		bundle.ApplyFuncContext(b.Context(), myBundle, func(context.Context, *bundle.Bundle) {})
	}
}

func BenchmarkComponentRequired(b *testing.B) { benchmarkMutator(b, validate.Required()) }

func BenchmarkComponentEnum(b *testing.B) { benchmarkMutator(b, validate.Enum()) }

func BenchmarkComponentRequiredWithReference(b *testing.B) {
	benchmarkMutatorWithReference(b, validate.Required())
}

func BenchmarkComponentEnumWithReference(b *testing.B) {
	benchmarkMutatorWithReference(b, validate.Enum())
}

func BenchmarkComponentNormalizePathsWithReference(b *testing.B) {
	benchmarkMutatorWithReference(b, mutator.NormalizePaths())
}

func BenchmarkComponentSingleNodeCluster(b *testing.B) {
	benchmarkMutator(b, validate.SingleNodeCluster())
}

func BenchmarkComponentTFOnlyReferences(b *testing.B) {
	benchmarkMutator(b, validate.TFOnlyReferences())
}

func BenchmarkComponentTranslatePaths(b *testing.B) { benchmarkMutator(b, mutator.TranslatePaths()) }

func BenchmarkComponentNormalizePaths(b *testing.B) { benchmarkMutator(b, mutator.NormalizePaths()) }

func BenchmarkComponentRewriteWorkspacePrefix(b *testing.B) {
	benchmarkMutator(b, mutator.RewriteWorkspacePrefix())
}

func BenchmarkComponentPrependWorkspacePrefix(b *testing.B) {
	benchmarkMutator(b, mutator.PrependWorkspacePrefix())
}

func BenchmarkComponentDropEmptyStrings(b *testing.B) {
	benchmarkMutator(b, mutator.DropEmptyStrings())
}

func BenchmarkComponentResolveVariableReferences(b *testing.B) {
	benchmarkMutator(b, mutator.ResolveVariableReferencesOnlyResources("bundle", "workspace", "variables"))
}

func BenchmarkComponentExpandGlobReferences(b *testing.B) {
	benchmarkMutator(b, libraries.ExpandGlobReferences())
}

// BenchmarkComponentLoad loads a configuration file with 1000 jobs (JSON is valid YAML).
func BenchmarkComponentLoad(b *testing.B) {
	var job map[string]any
	require.NoError(b, json.Unmarshal([]byte(jobExample), &job))
	jobs := map[string]any{}
	for i := range componentJobs {
		jobs[fmt.Sprintf("job_%d", i)] = job
	}
	raw, err := json.Marshal(map[string]any{
		"bundle":    map[string]any{"name": "benchmark"},
		"resources": map[string]any{"jobs": jobs},
	})
	require.NoError(b, err)
	require.True(b, strings.HasPrefix(string(raw), "{"))

	for b.Loop() {
		_, diags := config.LoadFromBytes("databricks.yml", raw)
		require.False(b, diags.HasError(), "%v", diags)
	}
}
