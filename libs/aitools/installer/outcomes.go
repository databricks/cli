package installer

import (
	"errors"

	"github.com/databricks/cli/libs/telemetry/protos"
)

// FirstFailureCategory returns the category of the first agent that failed or
// was skipped, or UNCATEGORIZED when none carries one.
func FirstFailureCategory(outcomes []AgentOutcome) protos.AitoolsErrorCategory {
	for _, o := range outcomes {
		if o.Status != OutcomeInstalled && o.ErrorCategory != "" && o.ErrorCategory != protos.AitoolsErrorCategoryUnspecified {
			return o.ErrorCategory
		}
	}
	return protos.AitoolsErrorCategoryUncategorized
}

// TopLevelFailure returns the errors of runErr that have no per-agent entry, joined, or nil when every
// error is a per-agent failure. A per-agent failure is reported in its agent entry and is not repeated in the
// top-level error and errorCategory fields.
func TopLevelFailure(runErr error) error {
	if _, ok := errors.AsType[*AgentErrors](runErr); !ok {
		return runErr
	}
	// A run error that joins per-agent failures with others keeps the others.
	joined, ok := runErr.(interface{ Unwrap() []error })
	if !ok {
		return nil
	}
	var others []error
	for _, err := range joined.Unwrap() {
		if _, ok := errors.AsType[*AgentErrors](err); !ok {
			others = append(others, err)
		}
	}
	return errors.Join(others...)
}
