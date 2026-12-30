package bundletest

import (
	"strconv"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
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

// BenchmarkResolveWholeBlockReferenceInEveryJob resolves new_cluster: ${var.cluster} in
// the job cluster of every job, a reference to a complex variable that replaces a whole
// block, at several numbers of jobs: the time per job should stay the same.
func BenchmarkResolveWholeBlockReferenceInEveryJob(b *testing.B) {
	for _, numJobs := range []int{500, 1000, 2000} {
		b.Run(strconv.Itoa(numJobs), func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				myBundle := Bundle(b, numJobs)
				myBundle.Config.Variables = map[string]*variable.Variable{"cluster": {
					Type: variable.VariableTypeComplex,
					Value: map[string]any{
						"spark_version": "15.4.x-scala2.12",
						"node_type_id":  "i3.xlarge",
						"num_workers":   2,
					},
				}}
				for i := range numJobs {
					p := structpath.NewPath(nil, "resources", "jobs", strconv.Itoa(i), "job_clusters", 0, "new_cluster")
					require.NoError(b, myBundle.Config.SetReference(p, "${var.cluster}"))
				}
				b.StartTimer()
				diags := bundle.Apply(b.Context(), myBundle, mutator.ResolveVariableReferencesOnlyResources("variables"))
				require.NoError(b, diags.Error())
			}
		})
	}
}

// BenchmarkListMutatorsWithReferencesInEveryJob runs the mutators that update a list in
// every job (expanding library globs, where nothing expands, and adding the current user
// to the permissions) on jobs that each hold references, at several numbers of jobs: the
// time per job should stay the same.
func BenchmarkListMutatorsWithReferencesInEveryJob(b *testing.B) {
	for _, numJobs := range []int{500, 1000, 2000} {
		b.Run(strconv.Itoa(numJobs), func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				myBundle := Bundle(b, numJobs)
				myBundle.Config.Workspace.CurrentUser = &config.User{User: &iam.User{UserName: "me@example.com"}}
				for i := range numJobs {
					job := structpath.NewPath(nil, "resources", "jobs", strconv.Itoa(i))
					myBundle.Config.Resources.Jobs[strconv.Itoa(i)].Permissions = []resources.JobPermission{{Level: "CAN_VIEW", GroupName: "readers"}}
					require.NoError(b, myBundle.Config.SetReference(structpath.NewStringKey(job, "max_concurrent_runs"), "${var.n}"))
					require.NoError(b, myBundle.Config.SetReference(structpath.NewPath(job, "tasks", 0, "max_retries"), "${var.n}"))
				}
				b.StartTimer()
				diags := bundle.ApplySeq(b.Context(), myBundle, libraries.ExpandGlobReferences(), resourcemutator.FixPermissions())
				require.NoError(b, diags.Error())
			}
		})
	}
}
