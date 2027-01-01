package validate

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/structs/structpath"
)

// maxEnvironmentDependencyBytes is the longest environment dependency entry, in bytes of
// UTF-8, that the Jobs API accepts. It rejects a longer one with an error such as "Field
// managedLibraries.Environment.dependencies has size 420, which is greater than 400 bytes".
const maxEnvironmentDependencyBytes = 400

// JobEnvironmentDependencySize errors when an entry of a job environment's spec.dependencies
// is longer than the Jobs API accepts, which otherwise only surfaces during deploy, after the
// bundle files are uploaded.
func JobEnvironmentDependencySize() bundle.ReadOnlyMutator {
	return &jobEnvironmentDependencySize{}
}

type jobEnvironmentDependencySize struct{ bundle.RO }

func (v *jobEnvironmentDependencySize) Name() string {
	return "validate:job_environment_dependency_size"
}

func (v *jobEnvironmentDependencySize) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	// Map iteration order is randomized; sort by key for stable output.
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Jobs)) {
		job := b.Config.Resources.Jobs[key]
		for i, env := range job.Environments {
			if env.Spec == nil {
				continue
			}
			for j, dep := range env.Spec.Dependencies {
				// The upload replaces a local path with its workspace path, and build and deploy
				// resolve ${artifacts.*} and ${resources.*} references, so their final length is
				// not known yet.
				if len(dep) <= maxEnvironmentDependencyBytes || libraries.IsEnvironmentDependencyLocal(dep) || structvar.ContainsVariableReference(dep) {
					continue
				}

				detail := fmt.Sprintf("The entry is in environment %q of job %q.", env.EnvironmentKey, key)
				// The hint is for a requirement line, such as one with --hash options, which
				// pip also reads from a requirements file. An entry that starts with a pip
				// option, such as "-r <path>", may already name one.
				if !strings.HasPrefix(dep, "-") {
					detail += ` To keep it, move it into a requirements file and list that file as "-r <path>".`
				}

				path := structpath.NewPath(nil, "resources", "jobs", key, "environments", i, "spec", "dependencies", j)
				diags = append(diags, diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   fmt.Sprintf("environment dependency is %d bytes; serverless accepts at most %d", len(dep), maxEnvironmentDependencyBytes),
					Detail:    detail,
					Locations: b.Config.GetLocationsOf(path),
					Paths:     []*structpath.PathNode{path},
				})
			}
		}
	}

	return diags
}
