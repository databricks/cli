package bundletest

import (
	"strconv"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/require"
)

// The benchmarks below run on a bundle where every job holds references in fields that
// are not strings, so their cost shows if it grows with the number of references.

// bundleWithReferences returns a bundle with componentJobs jobs, each with six
// references to var.n in integer fields.
func bundleWithReferences(b *testing.B) *bundle.Bundle {
	myBundle := Bundle(b, componentJobs)
	myBundle.Config.Variables = map[string]*variable.Variable{"n": {Value: 3}}
	for i := range componentJobs {
		job := structpath.NewPath(nil, "resources", "jobs", strconv.Itoa(i))
		for _, p := range []*structpath.PathNode{
			structpath.NewStringKey(job, "max_concurrent_runs"),
			structpath.NewStringKey(job, "timeout_seconds"),
			structpath.NewPath(job, "tasks", 0, "max_retries"),
			structpath.NewPath(job, "tasks", 1, "max_retries"),
			structpath.NewPath(job, "tasks", 2, "max_retries"),
			structpath.NewPath(job, "tasks", 0, "timeout_seconds"),
		} {
			require.NoError(b, myBundle.Config.SetReference(p, "${var.n}"))
		}
	}
	return myBundle
}

func BenchmarkResolveVariableReferencesInEveryJob(b *testing.B) {
	for b.Loop() {
		b.StopTimer()
		myBundle := bundleWithReferences(b)
		b.StartTimer()
		diags := bundle.Apply(b.Context(), myBundle, mutator.ResolveVariableReferencesOnlyResources("variables"))
		require.NoError(b, diags.Error())
	}
}

func BenchmarkReferencesUnderEveryJob(b *testing.B) {
	myBundle := bundleWithReferences(b)
	for b.Loop() {
		n := 0
		for i := range componentJobs {
			for range myBundle.Config.ReferencesUnder(structpath.NewPath(nil, "resources", "jobs", strconv.Itoa(i))) {
				n++
			}
		}
		require.Equal(b, 6*componentJobs, n)
	}
}
