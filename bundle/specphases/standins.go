package specphases

import (
	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/apps"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/trampoline"
)

// The mutators of the old load and initialize phases that still run around the engine, because
// the engine does not have the rule or the fact yet (bundle/spec/uncovered.txt). Each one goes
// when the engine covers what it stands in for. They run in the order of the old phases.
//
//	old mutator                                   stands in for
//	--------------------------------------------  -----------------------------------------------------------
//	after Open (load)
//	mutator.VerifyCliVersion                      bundle.databricks_cli_version#check#1-3
//
//	before Init, on the configuration as written
//	mutator.CollectEscapeTelemetry                the escape facts of the text before resolution
//	mutator.SnapshotJobRunValueTriggers           job_runs.*.lifecycle.triggers_state#managed#1 (snapshot)
//
//	after Init, on the configuration the engine left
//	mutator.WarnInternalFields                    a field tagged bundle:"internal" that the configuration
//	                                              sets: warned about and dropped (in Go after resources'
//	                                              references are resolved, before any mutator sets one)
//	resourcemutator.CapturePipelineDependencies   pipelines.*.lifecycle.depends_on#xform#1
//	mutator.RecordJobRunValueTriggers             job_runs.*.lifecycle.triggers_state#managed#1 (record)
//	mutator.ResolveJobRunValueTriggers            job_runs.*.lifecycle.triggers_state#managed#1 (resolve)
//	mutator.MarkSelectUsed                        the Telemetry.SelectUsed fact
//	validate.Required                             **#check#3
//	validate.Enum                                 **#check#4
//	validate.LibraryType                          a library entry that sets no library type
//	mutator.ValidateJobRunTriggers                job_runs.*.lifecycle.triggers[*]#check#1-9
//	resourcemutator.ConfigureAppThumbnail         apps.*.thumbnail#check#1-3
//	trampoline.WrapperWarning                     jobs.*.tasks[*].python_wheel_task#check#1
//	apps.Validate                                 apps.*#check#4 (the app permission warning)

func standInsAfterOpen() []bundle.Mutator {
	return []bundle.Mutator{
		mutator.VerifyCliVersion(),
	}
}

func standInsBeforeInit() []bundle.Mutator {
	return []bundle.Mutator{
		mutator.CollectEscapeTelemetry(),
		mutator.SnapshotJobRunValueTriggers(),
	}
}

func standInsAfterInit() []bundle.Mutator {
	return []bundle.Mutator{
		mutator.WarnInternalFields(),
		resourcemutator.CapturePipelineDependencies(),
		mutator.RecordJobRunValueTriggers(),
		mutator.ResolveJobRunValueTriggers(),
		mutator.MarkSelectUsed(),
		validate.Required(),
		validate.Enum(),
		validate.LibraryType(),
		mutator.ValidateJobRunTriggers(),
		resourcemutator.ConfigureAppThumbnail(),
		trampoline.WrapperWarning(),
		apps.Validate(),
	}
}
