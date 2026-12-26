package specphases

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/apps"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/trampoline"
	"github.com/databricks/cli/libs/diag"
)

// The mutators of the old load and initialize phases that still run around the engine, because
// the engine does not have the rule or the fact yet (bundle/spec/uncovered.txt). Each one goes
// when the engine covers what it stands in for. They run in the order of the old phases.
//
//	old mutator                                   stands in for
//	--------------------------------------------  -----------------------------------------------------------
//	before Init, on the configuration as written
//	mutator.CollectEscapeTelemetry                the escape facts of the text before resolution
//	mutator.SnapshotJobRunValueTriggers           job_runs.*.lifecycle.triggers_state#managed#1 (snapshot)
//
//	after Init, on the configuration the engine left
//	resourcemutator.CapturePipelineDependencies   pipelines.*.lifecycle.depends_on#rewrite#1
//	mutator.RecordJobRunValueTriggers             job_runs.*.lifecycle.triggers_state#managed#1 (record)
//	mutator.ResolveJobRunValueTriggers            job_runs.*.lifecycle.triggers_state#managed#1 (resolve)
//	mutator.MarkSelectUsed                        the Telemetry.SelectUsed fact
//	validate.Required, errors only                dashboards, warehouses, resources.*.*.grants[*]#check#1-2
//	(the engine's Check: the required and enum warnings of the schema)
//	validate.LibraryType                          a library entry that sets no library type
//	mutator.ValidateJobRunTriggers                job_runs.*.lifecycle.triggers[*]#check#1-9
//	resourcemutator.ConfigureAppThumbnail         apps.*.thumbnail#check#1-3
//	trampoline.WrapperWarning                     jobs.*.tasks[*].python_wheel_task#check#1
//	apps.Validate                                 apps.*#check#4 (the app permission warning)

func standInsBeforeInit() []bundle.Mutator {
	return []bundle.Mutator{
		mutator.CollectEscapeTelemetry(),
		mutator.SnapshotJobRunValueTriggers(),
	}
}

func standInsBeforeCheck() []bundle.Mutator {
	return []bundle.Mutator{
		resourcemutator.CapturePipelineDependencies(),
		mutator.RecordJobRunValueTriggers(),
		mutator.ResolveJobRunValueTriggers(),
		mutator.MarkSelectUsed(),
		requiredErrors{},
	}
}

func standInsAfterCheck() []bundle.Mutator {
	return []bundle.Mutator{
		validate.LibraryType(),
		mutator.ValidateJobRunTriggers(),
		resourcemutator.ConfigureAppThumbnail(),
		trampoline.WrapperWarning(),
		apps.Validate(),
	}
}

// requiredErrors is validate.Required without its warnings: those are the engine's (Check).
type requiredErrors struct{}

func (requiredErrors) Name() string { return "validate:required (errors)" }

func (requiredErrors) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var errs diag.Diagnostics
	for _, d := range validate.Required().Apply(ctx, b) {
		if d.Severity == diag.Error {
			errs = append(errs, d)
		}
	}
	return errs
}
