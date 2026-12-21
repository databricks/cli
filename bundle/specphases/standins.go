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
//	validate.NoVariableReferenceInResourceKey     resources.*.*#check#1, targets.*.resources.*.*#check#1
//	validate.UniqueResourceKeys                   resources.*.*#check#2, scripts.*#check#1
//
//	before Init, on the configuration as written
//	resourcemutator.RejectConfiguredAppThumbnail  apps.*.thumbnail#managed#1
//	validate.AllResourcesHaveValues               resources.*.*#check#3
//	validate.Scripts                              scripts.*.content#check#1-2, scripts.*.env.*#check#1
//	mutator.ValidateSecretValueIsVariable         secrets.*.value#check#1-5
//	validate.NoInterpolationInAuthConfig          the engine's rule, reported before the current user is
//	                                              fetched (the engine takes the user as an input)
//	mutator.CollectEscapeTelemetry                the escape facts of the text before resolution
//	mutator.SnapshotJobRunValueTriggers           job_runs.*.lifecycle.triggers_state#managed#1 (snapshot)
//
//	after Init, on the configuration the engine left
//	validate.NoPathSyntaxInResourceKey            resources.*.*#check#5,7
//	resourcemutator.CapturePipelineDependencies   pipelines.*.lifecycle.depends_on#xform#1
//	mutator.RecordJobRunValueTriggers             job_runs.*.lifecycle.triggers_state#managed#1 (record)
//	mutator.ResolveJobRunValueTriggers            job_runs.*.lifecycle.triggers_state#managed#1 (resolve)
//	mutator.MarkSelectUsed                        the Telemetry.SelectUsed fact
//	validate.Required                             **#check#3
//	validate.Enum                                 **#check#4
//	validate.NoStarInResourceKey                  resources.*.*#check#4,6; Telemetry.ResourceKeyHasStar
//	validate.PostgresDataApiSettings              postgres_data_apis.*#check#1
//	mutator.ValidateJobRunTriggers                job_runs.*.lifecycle.triggers[*]#check#1-9
//	validate.LifecycleDependsOn                   resources.*.*.lifecycle.depends_on[*].resource#check#1-2
//	validate.TFOnlyReferences                     resources.**#check#1; Telemetry.HasTfOnlyReferences
//	resourcemutator.ConfigureAppThumbnail         apps.*.thumbnail#check#1-3
//	trampoline.WrapperWarning                     jobs.*.tasks[*].python_wheel_task#check#1
//	apps.Validate                                 apps.*#check#1-3, apps.*.resources[*]#check#2

func standInsAfterOpen() []bundle.Mutator {
	return []bundle.Mutator{
		mutator.VerifyCliVersion(),
		validate.NoVariableReferenceInResourceKey(),
		validate.UniqueResourceKeys(),
	}
}

func standInsBeforeInit() []bundle.Mutator {
	return []bundle.Mutator{
		resourcemutator.RejectConfiguredAppThumbnail(),
		validate.AllResourcesHaveValues(),
		validate.Scripts(),
		mutator.ValidateSecretValueIsVariable(),
		validate.NoInterpolationInAuthConfig(),
		mutator.CollectEscapeTelemetry(),
		mutator.SnapshotJobRunValueTriggers(),
	}
}

func standInsAfterInit() []bundle.Mutator {
	return []bundle.Mutator{
		validate.NoPathSyntaxInResourceKey(),
		resourcemutator.CapturePipelineDependencies(),
		mutator.RecordJobRunValueTriggers(),
		mutator.ResolveJobRunValueTriggers(),
		mutator.MarkSelectUsed(),
		validate.Required(),
		validate.Enum(),
		validate.NoStarInResourceKey(),
		validate.PostgresDataApiSettings(),
		mutator.ValidateJobRunTriggers(),
		validate.LifecycleDependsOn(),
		validate.TFOnlyReferences(),
		resourcemutator.ConfigureAppThumbnail(),
		trampoline.WrapperWarning(),
		apps.Validate(),
	}
}
