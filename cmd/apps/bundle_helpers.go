package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/spf13/cobra"
)

const defaultAppWaitTimeout = 20 * time.Minute

// makeArgsOptionalWithBundle updates a command to allow optional NAME argument
// when running from a bundle directory.
func makeArgsOptionalWithBundle(cmd *cobra.Command, usage string) {
	cmd.Use = usage

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) > 1 {
			return fmt.Errorf("accepts at most 1 arg(s), received %d", len(args))
		}
		if len(args) == 1 {
			return nil
		}
		file, err := bundle.ConfigFileFromEnv(cmd.Context())
		if err != nil || file != "" {
			return err
		}
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		_, err = config.FileNames.FindInPath(wd)
		if errors.Is(err, config.ErrConfigFileNotFound) {
			return missingAppNameError(cmd)
		}
		if err != nil {
			return err
		}
		selected, diags := bundle.FindConfigFile(cmd.Context(), false)
		if err := diags.Error(); err != nil {
			return err
		}
		currentDir, err := os.Stat(wd)
		if err != nil {
			return err
		}
		selectedDir, err := os.Stat(filepath.Dir(selected))
		if err != nil {
			return err
		}
		// Filename-first discovery can select a parent YAML over this directory's JSON.
		if !os.SameFile(currentDir, selectedDir) {
			return missingAppNameError(cmd)
		}
		return nil
	}
}

func makeArgsOptionalAtBundleRoot(cmd *cobra.Command, usage string) {
	makeArgsOptionalWithBundle(cmd, usage)
	originalArgs := cmd.Args
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if err := originalArgs(cmd, args); err != nil {
			return err
		}
		if len(args) == 0 {
			return requireCwdAtBundleRoot(cmd)
		}
		return nil
	}
}

// Preserve explicit overrides from conventional bundle projects, while an
// arbitrary config filename also identifies its own project directory.
func requireCwdAtBundleRoot(cmd *cobra.Command) error {
	file, err := bundle.ConfigFileFromEnv(cmd.Context())
	if err != nil || file == "" {
		return err
	}
	root := filepath.Dir(file)
	selected, err := os.Stat(root)
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	current, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if os.SameFile(current, selected) {
		return nil
	}
	if _, err := config.FileNames.FindInPath(dir); err == nil {
		return nil
	} else if !errors.Is(err, config.ErrConfigFileNotFound) {
		return err
	}
	name := positionalArgName(cmd.Use)
	return fmt.Errorf("apps %s without %s requires a bundle configuration in the working directory or the selected root %s; change to a bundle project directory or provide %s to %s a single app", cmd.Name(), name, filepath.ToSlash(root), name, cmd.Name())
}

// missingAppNameError returns an error message that explains what the positional
// argument should be, and attempts to infer a suggestion from the local environment.
// The full subcommand path (e.g. "databricks apps start") is rendered from cmd so
// the usage line and "Did you mean?" hint match the verb the user actually ran.
func missingAppNameError(cmd *cobra.Command) error {
	hint := inferAppNameHint()
	commandPath := "databricks apps <command>"
	argName := "APP_NAME"
	if cmd != nil {
		if p := cmd.CommandPath(); p != "" {
			commandPath = p
		}
		if name := positionalArgName(cmd.Use); name != "" {
			argName = name
		}
	}
	msg := fmt.Sprintf(`missing required argument: %s

Usage: %s %s

%s is the name of the Databricks app to operate on.
Alternatively, run this command from a project directory containing
a bundle configuration file to auto-detect the app name.`, argName, commandPath, argName, argName)

	if hint != "" {
		msg += fmt.Sprintf("\n\nDid you mean?\n  %s %s", commandPath, hint)
	}

	return errors.New(msg)
}

func positionalArgName(use string) string {
	start := strings.Index(use, "[")
	end := strings.Index(use, "]")
	if start < 0 || end <= start {
		return ""
	}
	return use[start+1 : end]
}

// inferAppNameHint tries to suggest an app name from the local environment.
// Only returns a hint if the current directory looks like a Databricks app
// (contains app.yml or app.yaml), using the directory name as the suggestion.
func inferAppNameHint() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}

	for _, filename := range []string{"app.yml", "app.yaml"} {
		info, err := os.Stat(filepath.Join(wd, filename))
		if err == nil && info.Mode().IsRegular() {
			return filepath.Base(wd)
		}
	}

	return ""
}

// getAppNameFromArgs returns the app name from args or detects it from the bundle.
// Returns (appName, fromBundle, error).
func getAppNameFromArgs(cmd *cobra.Command, args []string) (string, bool, error) {
	if len(args) > 0 {
		return args[0], false, nil
	}

	appName := detectAppNameFromBundle(cmd)
	if appName != "" {
		return appName, true, nil
	}

	return "", false, errors.New("no app name provided and unable to detect from project configuration")
}

// updateCommandHelp updates the help text for a command to explain bundle behavior.
func updateCommandHelp(cmd *cobra.Command, commandVerb, commandName string) {
	cmd.Long = fmt.Sprintf(`%s an app.

When run from a Databricks Apps project directory (containing a bundle configuration file)
without a NAME argument, this command automatically detects the app name from
the project configuration and %ss it.

DATABRICKS_BUNDLE_ROOT can also select a bundle directory or configuration file
for app name detection.

When a NAME argument is provided, %ss the specified app using the API directly.

Arguments:
  NAME: The name of the app. Required unless the working directory contains a bundle
        configuration file or DATABRICKS_BUNDLE_ROOT selects a bundle.
        When provided, uses the specified name instead of auto-detection.

Examples:
  # %s app from a project directory (auto-detects app name)
  databricks apps %s

  # %s app from a specific target
  databricks apps %s --target prod

  # %s a specific app using the API (even from a project directory)
  databricks apps %s my-app`,
		commandVerb,
		commandName,
		commandName,
		commandVerb,
		commandName,
		commandVerb,
		commandName,
		commandVerb,
		commandName)
}

// isIdempotencyError checks if an error message indicates the operation is already in the desired state.
func isIdempotencyError(err error, keywords ...string) bool {
	if err == nil {
		return false
	}
	errMsg := err.Error()
	for _, keyword := range keywords {
		if strings.Contains(errMsg, keyword) {
			return true
		}
	}
	return false
}

// displayAppURL displays the app URL in a consistent format if available.
func displayAppURL(ctx context.Context, appInfo *apps.App) {
	if appInfo != nil && appInfo.Url != "" {
		cmdio.LogString(ctx, fmt.Sprintf("\n🔗 %s\n", appInfo.Url))
	}
}

// formatAppStatusMessage formats a user-friendly status message for an app.
func formatAppStatusMessage(appInfo *apps.App, appName, verb string) string {
	computeState := "unknown"
	if appInfo != nil && appInfo.ComputeStatus != nil {
		computeState = string(appInfo.ComputeStatus.State)
	}

	if appInfo != nil && appInfo.AppStatus != nil && appInfo.AppStatus.State == apps.ApplicationStateUnavailable {
		return fmt.Sprintf("⚠ App '%s' %s but is unavailable (compute: %s, app: %s)", appName, verb, computeState, appInfo.AppStatus.State)
	}

	if appInfo != nil && appInfo.ComputeStatus != nil {
		state := appInfo.ComputeStatus.State
		switch state {
		case apps.ComputeStateActive:
			if verb == "is deployed" {
				return fmt.Sprintf("✔ App '%s' is already running (status: %s)", appName, state)
			}
			return fmt.Sprintf("✔ App '%s' started successfully (status: %s)", appName, state)
		case apps.ComputeStateStarting:
			return fmt.Sprintf("⚠ App '%s' is already starting (status: %s)", appName, state)
		default:
			return fmt.Sprintf("✔ App '%s' status: %s", appName, state)
		}
	}

	return fmt.Sprintf("✔ App '%s' status: unknown", appName)
}

// getWaitTimeout gets the timeout value for app wait operations.
func getWaitTimeout(cmd *cobra.Command) time.Duration {
	timeout, _ := cmd.Flags().GetDuration("timeout")
	if timeout == 0 {
		timeout = defaultAppWaitTimeout
	}
	return timeout
}

// shouldWaitForCompletion checks if the command should wait for app operation completion.
func shouldWaitForCompletion(cmd *cobra.Command) bool {
	skipWait, _ := cmd.Flags().GetBool("no-wait")
	return !skipWait
}

// spinnerInterface matches the interface provided by cmdio.NewSpinner.
type spinnerInterface interface {
	Update(msg string)
	Close()
}

// createAppProgressCallback creates a progress callback for app operations.
func createAppProgressCallback(spinner spinnerInterface) func(*apps.App) {
	return func(i *apps.App) {
		if i.ComputeStatus == nil {
			return
		}
		statusMessage := i.ComputeStatus.Message
		if statusMessage == "" {
			statusMessage = fmt.Sprintf("current status: %s", i.ComputeStatus.State)
		}
		spinner.Update(statusMessage)
	}
}

// handleAlreadyInStateError handles idempotency errors and displays appropriate status.
// Returns true if the error was handled (already in desired state), false otherwise.
func handleAlreadyInStateError(ctx context.Context, cmd *cobra.Command, err error, appName string, keywords []string, verb string, wrapError ErrorWrapper) (bool, error) {
	if !isIdempotencyError(err, keywords...) {
		return false, nil
	}

	outputFormat := root.OutputType(cmd)
	if outputFormat != flags.OutputText {
		return true, nil
	}

	w := cmdctx.WorkspaceClient(ctx)
	appInfo, getErr := w.Apps.Get(ctx, apps.GetAppRequest{Name: appName})
	if getErr != nil {
		return true, wrapError(cmd, appName, getErr)
	}

	message := formatAppStatusMessage(appInfo, appName, verb)
	cmdio.LogString(ctx, message)
	displayAppURL(ctx, appInfo)
	return true, nil
}
