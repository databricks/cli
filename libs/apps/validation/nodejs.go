package validation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exec"
	"github.com/databricks/cli/libs/log"
)

const (
	packageManagerInstall   = "install"
	packageManagerRun       = "run"
	packageManagerIfPresent = "--if-present"
)

// ValidationNodeJs implements validation for Node.js-based projects.
type ValidationNodeJs struct{}

type validationStep struct {
	name        string
	args        []string
	errorPrefix string
	displayName string
	skipIf      func(workDir string, opts ValidateOptions) bool // Optional: skip step if this returns true
}

func (v *ValidationNodeJs) Validate(ctx context.Context, workDir string, opts ValidateOptions) (*ValidateResult, error) {
	log.Infof(ctx, "Starting Node.js validation: build + typecheck")
	startTime := time.Now()

	manager, err := DetectPackageManager(ctx, workDir)
	if err != nil {
		return nil, err
	}

	cmdio.LogString(ctx, "Validating project using "+manager+"...")

	// TODO: these steps could be changed to npx appkit [command] instead if we can determine its an appkit project.
	// Let the manager resolve scripts, including configured npm workspaces:
	// https://docs.npmjs.com/cli/using-npm/workspaces#running-commands-in-the-context-of-workspaces
	steps := []validationStep{
		{
			name:        packageManagerInstall,
			args:        []string{packageManagerInstall},
			errorPrefix: "Failed to install dependencies",
			displayName: "Installing dependencies",
			skipIf:      func(workDir string, _ ValidateOptions) bool { return hasNodeModules(workDir) },
		},
		{
			name:        "generate",
			args:        []string{packageManagerRun, packageManagerIfPresent, "typegen"},
			errorPrefix: "Failed to generate types",
			displayName: "Generating types",
		},
		{
			name:        "ast-grep-lint",
			args:        []string{packageManagerRun, packageManagerIfPresent, "lint:ast-grep"},
			errorPrefix: "AST-grep lint found violations",
			displayName: "Running AST-grep lint",
		},
		{
			name:        "typecheck",
			args:        []string{packageManagerRun, packageManagerIfPresent, "typecheck"},
			errorPrefix: "Failed to run client typecheck",
			displayName: "Type checking",
		},
		{
			name:        "build",
			args:        []string{packageManagerRun, packageManagerIfPresent, "build"},
			errorPrefix: "Failed to build",
			displayName: "Building",
		},
		{
			name:        "tests",
			args:        []string{packageManagerRun, packageManagerIfPresent, "test"},
			errorPrefix: "Failed to run tests",
			displayName: "Running tests",
			skipIf:      func(_ string, opts ValidateOptions) bool { return opts.SkipTests },
		},
	}

	for _, step := range steps {
		// Check if step should be skipped
		if step.skipIf != nil && step.skipIf(workDir, opts) {
			log.Debugf(ctx, "skipping %s (condition met)", step.name)
			cmdio.LogString(ctx, "⏭️  Skipped "+step.displayName)
			continue
		}
		command := manager + " " + strings.Join(step.args, " ")

		log.Debugf(ctx, "running %s...", step.name)

		// Run step with spinner
		stepStart := time.Now()
		var stepErr *ValidationDetail

		spinner := cmdio.NewSpinner(ctx)
		spinner.Update(step.displayName + "...")

		stepErr = runValidationCommand(ctx, workDir, command, opts.Env)

		spinner.Close()
		stepDuration := time.Since(stepStart)

		if stepErr != nil {
			log.Errorf(ctx, "%s failed (duration: %.1fs)", step.name, stepDuration.Seconds())
			cmdio.LogString(ctx, fmt.Sprintf("❌ %s failed (%.1fs)", step.displayName, stepDuration.Seconds()))
			return &ValidateResult{ //nolint:nilerr // validation error is returned in the ValidateResult struct
				Success: false,
				Message: step.errorPrefix,
				Details: stepErr,
			}, nil
		}

		log.Debugf(ctx, "✓ %s passed: duration=%.1fs", step.name, stepDuration.Seconds())
		cmdio.LogString(ctx, fmt.Sprintf("✅ %s (%.1fs)", step.displayName, stepDuration.Seconds()))
	}

	totalDuration := time.Since(startTime)
	log.Infof(ctx, "✓ all validation checks passed: total_duration=%.1fs", totalDuration.Seconds())

	return &ValidateResult{
		Success: true,
		Message: fmt.Sprintf("All validation checks passed (%.1fs)", totalDuration.Seconds()),
	}, nil
}

// hasNodeModules returns true if node_modules directory exists in the workDir.
func hasNodeModules(workDir string) bool {
	nodeModules := filepath.Join(workDir, "node_modules")
	info, err := os.Stat(nodeModules)
	return err == nil && info.IsDir()
}

// runValidationCommand executes a shell command in the specified directory, with env as its
// environment, or this process's if env is nil.
func runValidationCommand(ctx context.Context, workDir, command string, env []string) *ValidationDetail {
	executor, err := exec.NewCommandExecutor(workDir)
	if err != nil {
		return &ValidationDetail{
			ExitCode: -1,
			Stderr:   fmt.Sprintf("Failed to create command executor: %v", err),
		}
	}
	executor.WithEnv(env)

	output, err := executor.ExecAndCapture(ctx, command)
	if err != nil {
		return &ValidationDetail{
			ExitCode: -1,
			Stderr:   fmt.Sprintf("Failed to execute command: %v", err),
		}
	}

	if output.ExitCode != 0 {
		return &ValidationDetail{
			ExitCode: output.ExitCode,
			Stdout:   string(output.Stdout),
			Stderr:   string(output.Stderr),
		}
	}

	return nil
}
