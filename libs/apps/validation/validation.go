package validation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/libs/apps/packagejson"
)

// ValidationDetail contains detailed output from a failed validation.
type ValidationDetail struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

func (vd *ValidationDetail) Error() string {
	return fmt.Sprintf("validation failed (exit code %d)\nStdout:\n%s\nStderr:\n%s",
		vd.ExitCode, vd.Stdout, vd.Stderr)
}

// ValidateResult contains the outcome of a validation operation.
type ValidateResult struct {
	Success     bool              `json:"success"`
	Message     string            `json:"message"`
	Details     *ValidationDetail `json:"details,omitempty"`
	ProgressLog []string          `json:"progress_log,omitempty"`
}

func (vr *ValidateResult) String() string {
	var sb strings.Builder

	if len(vr.ProgressLog) > 0 {
		sb.WriteString("Validation Progress:\n")
		for _, entry := range vr.ProgressLog {
			sb.WriteString(entry)
			sb.WriteByte('\n')
		}
		sb.WriteByte('\n')
	}

	if vr.Success {
		sb.WriteString("✅ ")
		sb.WriteString(vr.Message)
	} else {
		sb.WriteString("❌ ")
		sb.WriteString(vr.Message)
		if vr.Details != nil {
			fmt.Fprintf(&sb, "\n\nExit code: %d\n\nStdout:\n%s\n\nStderr:\n%s",
				vr.Details.ExitCode, vr.Details.Stdout, vr.Details.Stderr)
		}
	}

	return sb.String()
}

// ValidateOptions configures validation behavior.
type ValidateOptions struct {
	SkipTests bool // Skip running tests for faster validation

	// Env is the environment of the commands the validation runs, in the form of os.Environ.
	// Nil means this process's environment.
	Env []string
}

// Validation defines the interface for project validation strategies.
type Validation interface {
	Validate(ctx context.Context, workDir string, opts ValidateOptions) (*ValidateResult, error)
}

// GetProjectValidator returns the appropriate validator based on project type.
// Returns nil if no validator is applicable.
func GetProjectValidator(workDir string) Validation {
	// Check for Node.js project (package.json exists)
	packageJSON := filepath.Join(workDir, packagejson.FileName)
	if _, err := os.Stat(packageJSON); err == nil {
		return &ValidationNodeJs{}
	}
	// TODO: Extend this with other project types as needed (e.g. python, etc.)
	return nil
}
