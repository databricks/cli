package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
)

// FastValidate runs a subset of fast validation checks. This is a subset of the full
// suite of validation mutators that satisfy ANY ONE of the following criteria:
//
// 1. No file i/o or network requests are made in the mutator.
// 2. The validation is blocking for bundle deployments.
//
// The full suite of validation mutators is available in the [Validate] mutator.
type fastValidate struct {
	bundle.RO
	referenceableResourceKeys bool
}

func FastValidate() bundle.ReadOnlyMutator {
	return &fastValidate{referenceableResourceKeys: true}
}

// FastValidateForMigration is FastValidate without ReferenceableResourceKeys, for "bundle
// deployment migrate". Migration converts the Terraform state without planning what is linked
// by reference, and "bundle deployment unbind" and "bind", which rename a deployed key without
// recreating the resource, need a migrated state. Plan and deploy still run the check.
func FastValidateForMigration() bundle.ReadOnlyMutator {
	return &fastValidate{}
}

func (f *fastValidate) Name() string {
	return "fast_validate(readonly)"
}

func (f *fastValidate) Apply(ctx context.Context, rb *bundle.Bundle) diag.Diagnostics {
	mutators := []bundle.ReadOnlyMutator{
		// Fast mutators with only in-memory checks
		JobClusterKeyDefined(),
		JobTaskClusterSpec(),
		JobTableUpdateCondition(),
		JobEnvironmentDependencySize(),
		ResourceRunAsIdentity(),

		// Blocking mutators. Deployments will fail if these checks fail.
		ValidateArtifactPath(),
	}
	if f.referenceableResourceKeys {
		mutators = append(mutators, ReferenceableResourceKeys())
	}
	bundle.ApplyParallel(ctx, rb, mutators...)

	return nil
}
