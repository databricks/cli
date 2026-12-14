package validate

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// JobDbtProfilesDirectory errors when a dbt task's profiles_directory is an absolute path,
// such as one built from ${workspace.file_path}. The Jobs API only accepts a path relative to
// project_directory or a cloud storage URI, and rejects an absolute path during deploy, after
// the bundle files are uploaded, with an error about illegal characters or directory traversal.
func JobDbtProfilesDirectory() bundle.ReadOnlyMutator {
	return &jobDbtProfilesDirectory{}
}

type jobDbtProfilesDirectory struct{ bundle.RO }

func (v *jobDbtProfilesDirectory) Name() string {
	return "validate:job_dbt_profiles_directory"
}

func (v *jobDbtProfilesDirectory) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	// Map iteration order is randomized; sort by key for stable output.
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Jobs)) {
		job := b.Config.Resources.Jobs[key]
		for i, task := range job.Tasks {
			taskPath := structpath.NewPath(nil, "resources", "jobs", key, "tasks", i)
			diags = append(diags, checkDbtProfilesDirectory(b, task.DbtTask, taskPath)...)

			// The Jobs API rejects nested for_each_task, so one level is sufficient.
			if task.ForEachTask != nil {
				diags = append(diags, checkDbtProfilesDirectory(b, task.ForEachTask.Task.DbtTask, structpath.NewPath(taskPath, "for_each_task", "task"))...)
			}
		}
	}

	return diags
}

func checkDbtProfilesDirectory(b *bundle.Bundle, task *jobs.DbtTask, taskPath *structpath.PathNode) diag.Diagnostics {
	if task == nil || !isAbsolutePath(task.ProfilesDirectory) {
		return nil
	}

	profiles := path.Clean(task.ProfilesDirectory)
	project := path.Clean(task.ProjectDirectory)
	detail := "Move the profiles inside project_directory and set it to a path relative to project_directory, or set it to a dbfs:/, s3:/, gs:/, abfs:/ or abfss:/ URI."
	if profiles == project {
		detail = `It is project_directory itself: set it to ".".`
	} else if rel, ok := strings.CutPrefix(profiles, project+"/"); ok {
		detail = fmt.Sprintf("It is inside project_directory: set it to %q.", rel)
	}

	p := structpath.NewPath(taskPath, "dbt_task", "profiles_directory")
	return diag.Diagnostics{{
		Severity:  diag.Error,
		Summary:   "dbt_task.profiles_directory must be relative to project_directory",
		Detail:    detail,
		Locations: b.Config.GetLocationsOf(p),
		Paths:     []*structpath.PathNode{p},
	}}
}

// With sync_mode: immutable, workspace.file_path is still a reference to the snapshot here;
// it resolves to an absolute workspace path only after the snapshot is created.
func isAbsolutePath(p string) bool {
	return path.IsAbs(p) || strings.HasPrefix(p, resources.SnapshotFullPathRef)
}
