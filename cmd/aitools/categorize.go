package aitools

import (
	"errors"

	"charm.land/huh/v2"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/telemetry/protos"
)

func withCategory(err error, category protos.AitoolsErrorCategory) error {
	return installer.WithErrorCategory(err, category)
}

func classifyInstallError(err error) protos.AitoolsErrorCategory {
	return installer.ErrorCategory(err)
}

// promptError tags a non-nil prompt failure. A user abort (Ctrl-C) keeps its own
// classification so the funnel reports it as CANCELLED, not as a failure.
// Any other error of a prompt step is PROMPT_FAILED, even one with an OS
// error type: the prompt library wraps a failure to open the terminal as an
// *fs.PathError, and FILESYSTEM would point at the skill files instead.
func promptError(err error) error {
	if errors.Is(err, huh.ErrUserAborted) {
		return err
	}
	return withCategory(err, protos.AitoolsErrorCategoryPromptFailed)
}
