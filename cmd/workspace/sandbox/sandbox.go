// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/sandbox"
	sandboxv1 "github.com/databricks/sdk-go/sandbox/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "sandbox",
	Short:   `*Beta* Create, manage, and control the lifecycle of sandboxes -- isolated, pre-configured, low-latency Serverless compute environments for running code.`,
	GroupID: "sandbox",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

Create, manage, and control the lifecycle of sandboxes -- isolated,
  pre-configured, low-latency Serverless compute environments for running code.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newCreateDirectory(ctx))
	cmd.AddCommand(newCreateSandbox(ctx))
	cmd.AddCommand(newDeletePath(ctx))
	cmd.AddCommand(newDeleteSandbox(ctx))
	cmd.AddCommand(newDownloadFile())
	cmd.AddCommand(newExecuteCommandSync())
	cmd.AddCommand(newGetMetadata(ctx))
	cmd.AddCommand(newGetSandbox(ctx))
	cmd.AddCommand(newListCommands(ctx))
	cmd.AddCommand(newListDirectoryContents(ctx))
	cmd.AddCommand(newListSandboxes(ctx))
	cmd.AddCommand(newRenamePath(ctx))
	cmd.AddCommand(newStartSandbox(ctx))
	cmd.AddCommand(newStopSandbox(ctx))
	cmd.AddCommand(newUpdateSandbox())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-directory command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDirectoryOverrides []func(
	*cobra.Command,
	*sandbox.CreateDirectoryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDirectoryModularOverrides []func(
	*cobra.Command,
	*sandboxv1.CreateDirectoryRequest,
)

func newCreateDirectory(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newCreateDirectoryLegacy, newCreateDirectoryModular)
}

func newCreateDirectoryLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createDirectoryReq sandbox.CreateDirectoryRequest
	var createDirectoryJson flags.JsonFlag

	cmd.Flags().Var(&createDirectoryJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createDirectoryReq.Parents, "parents", createDirectoryReq.Parents, `Whether to create missing parent directories.`)

	cmd.Use = "create-directory PARENT PATH"
	cmd.Short = `*Beta* Create a directory.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a directory.

  Creates a directory, including missing parent directories by default.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the directory.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'path' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createDirectoryJson.Unmarshal(&createDirectoryReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		createDirectoryReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createDirectoryReq.Path = args[1]
		}

		response, err := w.Sandbox.CreateDirectory(ctx, createDirectoryReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDirectoryOverrides {
		fn(cmd, &createDirectoryReq)
	}

	return cmd
}

func newCreateDirectoryModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createDirectoryReq sandboxv1.CreateDirectoryRequest
	var createDirectoryJson flags.JsonFlag

	cmd.Flags().Var(&createDirectoryJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createDirectoryReq.Parents, "parents", `Whether to create missing parent directories.`)

	cmd.Use = "create-directory PARENT PATH"
	cmd.Short = `*Beta* Create a directory.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a directory.

  Creates a directory, including missing parent directories by default.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the directory.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'path' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createDirectoryJson, &createDirectoryReq, &climodMapping, "sandbox/v1.CreateDirectoryRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		createDirectoryReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createDirectoryReq.Path = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createDirectoryReq.Path == nil {
			createDirectoryReq.Path = new(string)
		}

		response, err := c.CreateDirectory(ctx, createDirectoryReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDirectoryModularOverrides {
		fn(cmd, &createDirectoryReq)
	}

	return cmd
}

// start create-sandbox command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSandboxOverrides []func(
	*cobra.Command,
	*sandbox.CreateSandboxRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSandboxModularOverrides []func(
	*cobra.Command,
	*sandboxv1.CreateSandboxRequest,
)

func newCreateSandbox(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newCreateSandboxLegacy, newCreateSandboxModular)
}

func newCreateSandboxLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSandboxReq sandbox.CreateSandboxRequest
	createSandboxReq.Sandbox = sandbox.Sandbox{}
	var createSandboxJson flags.JsonFlag

	cmd.Flags().Var(&createSandboxJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSandboxReq.Sandbox.DisplayName, "display-name", createSandboxReq.Sandbox.DisplayName, `Human-readable display label for the sandbox.`)
	// TODO: complex arg: metadata
	cmd.Flags().StringVar(&createSandboxReq.Sandbox.Name, "name", createSandboxReq.Sandbox.Name, `The sandbox resource name, in the form sandboxes/{sandbox_id}.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-sandbox SANDBOX_ID"
	cmd.Short = `*Beta* Create a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a sandbox.

  Creates a sandbox with the given sandbox_id and starts provisioning it.
  Provisioning is asynchronous: the response usually shows the sandbox in
  SANDBOX_STATE_PENDING, so poll GetSandbox until the state is
  SANDBOX_STATE_RUNNING before running commands in it. A sandbox that fails to
  provision ends in SANDBOX_STATE_STOPPED. Returns ALREADY_EXISTS if a sandbox
  with the same ID already exists in the workspace.

  Arguments:
    SANDBOX_ID: Client-supplied ID that becomes the final path segment of the resource
      name. It must start with a lowercase letter, contain only lowercase
      letters, digits and hyphens, end with a letter or digit, and be at most 63
      characters long. Values shaped like a UUID are rejected.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createSandboxJson.Unmarshal(&createSandboxReq.Sandbox)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		createSandboxReq.SandboxId = args[0]

		response, err := w.Sandbox.CreateSandbox(ctx, createSandboxReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSandboxOverrides {
		fn(cmd, &createSandboxReq)
	}

	return cmd
}

func newCreateSandboxModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSandboxReq sandboxv1.CreateSandboxRequest
	createSandboxReq.Sandbox = &sandboxv1.Sandbox{}
	var createSandboxJson flags.JsonFlag

	cmd.Flags().Var(&createSandboxJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSandboxReq.Sandbox.DisplayName, "display-name", `Human-readable display label for the sandbox.`)
	flags.PtrVar(cmd.Flags(), &createSandboxReq.Sandbox.Name, "name", `The sandbox resource name, in the form sandboxes/{sandbox_id}.`)

	cmd.Use = "create-sandbox SANDBOX_ID"
	cmd.Short = `*Beta* Create a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a sandbox.

  Creates a sandbox with the given sandbox_id and starts provisioning it.
  Provisioning is asynchronous: the response usually shows the sandbox in
  SANDBOX_STATE_PENDING, so poll GetSandbox until the state is
  SANDBOX_STATE_RUNNING before running commands in it. A sandbox that fails to
  provision ends in SANDBOX_STATE_STOPPED. Returns ALREADY_EXISTS if a sandbox
  with the same ID already exists in the workspace.

  Arguments:
    SANDBOX_ID: Client-supplied ID that becomes the final path segment of the resource
      name. It must start with a lowercase letter, contain only lowercase
      letters, digits and hyphens, end with a letter or digit, and be at most 63
      characters long. Values shaped like a UUID are rejected.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSandboxJson, createSandboxReq.Sandbox, &climodMapping, "sandbox/v1.Sandbox")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		createSandboxReq.SandboxId = &args[0]

		response, err := c.CreateSandbox(ctx, createSandboxReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSandboxModularOverrides {
		fn(cmd, &createSandboxReq)
	}

	return cmd
}

// start delete-path command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deletePathOverrides []func(
	*cobra.Command,
	*sandbox.DeletePathRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deletePathModularOverrides []func(
	*cobra.Command,
	*sandboxv1.DeletePathRequest,
)

func newDeletePath(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newDeletePathLegacy, newDeletePathModular)
}

func newDeletePathLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deletePathReq sandbox.DeletePathRequest
	var deletePathJson flags.JsonFlag

	cmd.Flags().Var(&deletePathJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&deletePathReq.Recursive, "recursive", deletePathReq.Recursive, `Required for a non-empty directory.`)

	cmd.Use = "delete-path PARENT PATH"
	cmd.Short = `*Beta* Delete a file or directory.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a file or directory.

  Deletes a file or directory. Set recursive to delete a non-empty directory.
  Succeeds if the file or directory does not exist.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the entry to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'path' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := deletePathJson.Unmarshal(&deletePathReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		deletePathReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			deletePathReq.Path = args[1]
		}

		response, err := w.Sandbox.DeletePath(ctx, deletePathReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deletePathOverrides {
		fn(cmd, &deletePathReq)
	}

	return cmd
}

func newDeletePathModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deletePathReq sandboxv1.DeletePathRequest
	var deletePathJson flags.JsonFlag

	cmd.Flags().Var(&deletePathJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &deletePathReq.Recursive, "recursive", `Required for a non-empty directory.`)

	cmd.Use = "delete-path PARENT PATH"
	cmd.Short = `*Beta* Delete a file or directory.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a file or directory.

  Deletes a file or directory. Set recursive to delete a non-empty directory.
  Succeeds if the file or directory does not exist.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the entry to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'path' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&deletePathJson, &deletePathReq, &climodMapping, "sandbox/v1.DeletePathRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		deletePathReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			deletePathReq.Path = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if deletePathReq.Path == nil {
			deletePathReq.Path = new(string)
		}

		response, err := c.DeletePath(ctx, deletePathReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deletePathModularOverrides {
		fn(cmd, &deletePathReq)
	}

	return cmd
}

// start delete-sandbox command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSandboxOverrides []func(
	*cobra.Command,
	*sandbox.DeleteSandboxRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSandboxModularOverrides []func(
	*cobra.Command,
	*sandboxv1.DeleteSandboxRequest,
)

func newDeleteSandbox(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newDeleteSandboxLegacy, newDeleteSandboxModular)
}

func newDeleteSandboxLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSandboxReq sandbox.DeleteSandboxRequest

	cmd.Use = "delete-sandbox NAME"
	cmd.Short = `*Beta* Delete a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a sandbox.

  Deletes a sandbox, including the data in its home directory. A pending or
  running sandbox is stopped first and is removed once the teardown completes,
  after which GetSandbox returns NOT_FOUND. Deleting a sandbox that is already
  being deleted succeeds.

  Arguments:
    NAME: Resource name of the sandbox to delete, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteSandboxReq.Name = args[0]

		err = w.Sandbox.DeleteSandbox(ctx, deleteSandboxReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSandboxOverrides {
		fn(cmd, &deleteSandboxReq)
	}

	return cmd
}

func newDeleteSandboxModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSandboxReq sandboxv1.DeleteSandboxRequest

	cmd.Use = "delete-sandbox NAME"
	cmd.Short = `*Beta* Delete a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a sandbox.

  Deletes a sandbox, including the data in its home directory. A pending or
  running sandbox is stopped first and is removed once the teardown completes,
  after which GetSandbox returns NOT_FOUND. Deleting a sandbox that is already
  being deleted succeeds.

  Arguments:
    NAME: Resource name of the sandbox to delete, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		deleteSandboxReq.Name = &args[0]

		err = c.DeleteSandbox(ctx, deleteSandboxReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSandboxModularOverrides {
		fn(cmd, &deleteSandboxReq)
	}

	return cmd
}

// start download-file command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var downloadFileOverrides []func(
	*cobra.Command,
	*sandbox.DownloadFileRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var downloadFileModularOverrides []func(
	*cobra.Command,
	*sandboxv1.DownloadFileRequest,
)

func newDownloadFile() *cobra.Command {
	cmd := &cobra.Command{}

	var downloadFileReq sandbox.DownloadFileRequest

	cmd.Flags().StringVar(&downloadFileReq.ByteRange, "byte-range", downloadFileReq.ByteRange, `A single byte range, such as bytes=0-1023 or bytes=-1024.`)
	cmd.Flags().StringVar(&downloadFileReq.IfMatch, "if-match", downloadFileReq.IfMatch, `Entity tags or *.`)
	cmd.Flags().StringVar(&downloadFileReq.IfModifiedSince, "if-modified-since", downloadFileReq.IfModifiedSince, `An HTTP-date.`)
	cmd.Flags().StringVar(&downloadFileReq.IfNoneMatch, "if-none-match", downloadFileReq.IfNoneMatch, `Entity tags or *.`)
	cmd.Flags().StringVar(&downloadFileReq.IfRange, "if-range", downloadFileReq.IfRange, `A strong entity tag.`)
	cmd.Flags().StringVar(&downloadFileReq.IfUnmodifiedSince, "if-unmodified-since", downloadFileReq.IfUnmodifiedSince, `An HTTP-date.`)

	cmd.Use = "download-file PARENT PATH"
	cmd.Short = `*Beta* Download a file.`
	cmd.Long = `This command is in Beta and may change without notice.

Download a file.

  Downloads a file as raw bytes. Supports byte ranges and conditional requests.
  Stopped sandboxes with persistence enabled start automatically. Symbolic links
  are followed.

  Arguments:
    PARENT: The sandbox resource name, in the form sandboxes/{sandbox_id}.
    PATH: The absolute UTF-8 path of the file inside the sandbox.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		downloadFileReq.Parent = args[0]
		downloadFileReq.Path = args[1]

		response, err := w.Sandbox.DownloadFile(ctx, downloadFileReq)
		if err != nil {
			return err
		}

		defer response.Contents.Close()
		return cmdio.Render(ctx, response.Contents)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range downloadFileOverrides {
		fn(cmd, &downloadFileReq)
	}

	return cmd
}

// start execute-command-sync command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var executeCommandSyncOverrides []func(
	*cobra.Command,
	*sandbox.ExecuteCommandSyncRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var executeCommandSyncModularOverrides []func(
	*cobra.Command,
	*sandboxv1.ExecuteCommandSyncRequest,
)

func newExecuteCommandSync() *cobra.Command {
	cmd := &cobra.Command{}

	var executeCommandSyncReq sandbox.ExecuteCommandSyncRequest
	var executeCommandSyncJson flags.JsonFlag

	cmd.Flags().Var(&executeCommandSyncJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: args
	// TODO: map via StringToStringVar: envs
	var executionTimeoutParam string
	cmd.Flags().StringVar(&executionTimeoutParam, "execution-timeout", executionTimeoutParam, `Maximum execution duration.`)

	cmd.Use = "execute-command-sync NAME CMD"
	cmd.Short = `*Beta* Run a command in a sandbox and wait for its result.`
	cmd.Long = `This command is in Beta and may change without notice.

Run a command in a sandbox and wait for its result.

  Runs a command in the sandbox and blocks until it exits, returning the
  captured stdout, stderr and exit code in a single response.

  Captures the first 512 KiB of stdout and stderr independently, measured as raw
  bytes before UTF-8 conversion. Excess output is discarded and truncated is set
  without stopping the command.

  Requests are limited to 55 seconds. Use streaming command execution for
  longer-running commands.

  Arguments:
    NAME: Resource name of the sandbox to run the command in, in the form
      sandboxes/{sandbox_id}. Bound from the URL path.
    CMD: Program to execute (e.g. /bin/echo).`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME as positional arguments. Provide 'cmd' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := executeCommandSyncJson.Unmarshal(&executeCommandSyncReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		executeCommandSyncReq.Name = args[0]
		if !cmd.Flags().Changed("json") {
			executeCommandSyncReq.Cmd = args[1]
		}

		if executionTimeoutParam != "" {
			executionTimeoutBytes := []byte(fmt.Sprintf("\"%s\"", executionTimeoutParam))
			var executionTimeoutField duration.Duration
			err = json.Unmarshal(executionTimeoutBytes, &executionTimeoutField)
			if err != nil {
				return fmt.Errorf("invalid EXECUTION_TIMEOUT: %s", executionTimeoutParam)
			}
			executeCommandSyncReq.ExecutionTimeout = &executionTimeoutField
		}

		response, err := w.Sandbox.ExecuteCommandSync(ctx, executeCommandSyncReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range executeCommandSyncOverrides {
		fn(cmd, &executeCommandSyncReq)
	}

	return cmd
}

// start get-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMetadataOverrides []func(
	*cobra.Command,
	*sandbox.GetMetadataRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMetadataModularOverrides []func(
	*cobra.Command,
	*sandboxv1.GetMetadataRequest,
)

func newGetMetadata(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newGetMetadataLegacy, newGetMetadataModular)
}

func newGetMetadataLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMetadataReq sandbox.GetMetadataRequest

	cmd.Use = "get-metadata PARENT PATH"
	cmd.Short = `*Beta* Get file or directory metadata.`
	cmd.Long = `This command is in Beta and may change without notice.

Get file or directory metadata.

  Gets file or directory metadata. For a symbolic link, returns the link's own
  metadata.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the entry to inspect.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getMetadataReq.Parent = args[0]
		getMetadataReq.Path = args[1]

		response, err := w.Sandbox.GetMetadata(ctx, getMetadataReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMetadataOverrides {
		fn(cmd, &getMetadataReq)
	}

	return cmd
}

func newGetMetadataModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMetadataReq sandboxv1.GetMetadataRequest

	cmd.Use = "get-metadata PARENT PATH"
	cmd.Short = `*Beta* Get file or directory metadata.`
	cmd.Long = `This command is in Beta and may change without notice.

Get file or directory metadata.

  Gets file or directory metadata. For a symbolic link, returns the link's own
  metadata.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the entry to inspect.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		getMetadataReq.Parent = &args[0]
		getMetadataReq.Path = &args[1]

		response, err := c.GetMetadata(ctx, getMetadataReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMetadataModularOverrides {
		fn(cmd, &getMetadataReq)
	}

	return cmd
}

// start get-sandbox command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSandboxOverrides []func(
	*cobra.Command,
	*sandbox.GetSandboxRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSandboxModularOverrides []func(
	*cobra.Command,
	*sandboxv1.GetSandboxRequest,
)

func newGetSandbox(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newGetSandboxLegacy, newGetSandboxModular)
}

func newGetSandboxLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSandboxReq sandbox.GetSandboxRequest

	cmd.Use = "get-sandbox NAME"
	cmd.Short = `*Beta* Get a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a sandbox.

  Retrieves a Sandbox by name.

  Arguments:
    NAME: Resource name of the sandbox to retrieve, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getSandboxReq.Name = args[0]

		response, err := w.Sandbox.GetSandbox(ctx, getSandboxReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSandboxOverrides {
		fn(cmd, &getSandboxReq)
	}

	return cmd
}

func newGetSandboxModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSandboxReq sandboxv1.GetSandboxRequest

	cmd.Use = "get-sandbox NAME"
	cmd.Short = `*Beta* Get a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a sandbox.

  Retrieves a Sandbox by name.

  Arguments:
    NAME: Resource name of the sandbox to retrieve, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		getSandboxReq.Name = &args[0]

		response, err := c.GetSandbox(ctx, getSandboxReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSandboxModularOverrides {
		fn(cmd, &getSandboxReq)
	}

	return cmd
}

// start list-commands command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCommandsOverrides []func(
	*cobra.Command,
	*sandbox.ListCommandsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCommandsModularOverrides []func(
	*cobra.Command,
	*sandboxv1.ListCommandsRequest,
)

func newListCommands(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newListCommandsLegacy, newListCommandsModular)
}

func newListCommandsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listCommandsReq sandbox.ListCommandsRequest

	cmd.Flags().IntVar(&listCommandsReq.PageSize, "page-size", listCommandsReq.PageSize, `Maximum number of commands to return.`)
	cmd.Flags().StringVar(&listCommandsReq.PageToken, "page-token", listCommandsReq.PageToken, `Page token returned by a previous ListCommands call.`)

	cmd.Use = "list-commands PARENT"
	cmd.Short = `*Beta* List the tracked command executions in a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

List the tracked command executions in a sandbox.

  Lists the tracked command executions (running and completed) in a sandbox,
  newest first.

  Arguments:
    PARENT: The sandbox whose commands to list, in the form sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listCommandsReq.Parent = args[0]

		response, err := w.Sandbox.ListCommands(ctx, listCommandsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCommandsOverrides {
		fn(cmd, &listCommandsReq)
	}

	return cmd
}

func newListCommandsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listCommandsReq sandboxv1.ListCommandsRequest
	flags.PtrVar(cmd.Flags(), &listCommandsReq.PageSize, "page-size", `Maximum number of commands to return.`)
	flags.PtrVar(cmd.Flags(), &listCommandsReq.PageToken, "page-token", `Page token returned by a previous ListCommands call.`)

	cmd.Use = "list-commands PARENT"
	cmd.Short = `*Beta* List the tracked command executions in a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

List the tracked command executions in a sandbox.

  Lists the tracked command executions (running and completed) in a sandbox,
  newest first.

  Arguments:
    PARENT: The sandbox whose commands to list, in the form sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		listCommandsReq.Parent = &args[0]

		response, err := c.ListCommands(ctx, listCommandsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCommandsModularOverrides {
		fn(cmd, &listCommandsReq)
	}

	return cmd
}

// start list-directory-contents command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDirectoryContentsOverrides []func(
	*cobra.Command,
	*sandbox.ListDirectoryContentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDirectoryContentsModularOverrides []func(
	*cobra.Command,
	*sandboxv1.ListDirectoryContentsRequest,
)

func newListDirectoryContents(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newListDirectoryContentsLegacy, newListDirectoryContentsModular)
}

func newListDirectoryContentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listDirectoryContentsReq sandbox.ListDirectoryContentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listDirectoryContentsLimit int

	cmd.Flags().IntVar(&listDirectoryContentsReq.PageSize, "page-size", listDirectoryContentsReq.PageSize, `Zero uses the default of 1000; values above 1000 are clamped to 1000.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDirectoryContentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listDirectoryContentsReq.PageToken, "page-token", listDirectoryContentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-directory-contents PARENT PATH"
	cmd.Short = `*Beta* List directory contents.`
	cmd.Long = `This command is in Beta and may change without notice.

List directory contents.

  Lists a directory's immediate children in UTF-8 name order. Later pages may
  reflect concurrent changes.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the directory.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listDirectoryContentsReq.Parent = args[0]
		listDirectoryContentsReq.Path = args[1]

		response := w.Sandbox.ListDirectoryContents(ctx, listDirectoryContentsReq)
		if listDirectoryContentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDirectoryContentsLimit)
		}
		if listDirectoryContentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDirectoryContentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDirectoryContentsOverrides {
		fn(cmd, &listDirectoryContentsReq)
	}

	return cmd
}

func newListDirectoryContentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listDirectoryContentsReq sandboxv1.ListDirectoryContentsRequest
	var listDirectoryContentsLimit int
	flags.PtrVar(cmd.Flags(), &listDirectoryContentsReq.PageSize, "page-size", `Zero uses the default of 1000; values above 1000 are clamped to 1000.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDirectoryContentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listDirectoryContentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-directory-contents PARENT PATH"
	cmd.Short = `*Beta* List directory contents.`
	cmd.Long = `This command is in Beta and may change without notice.

List directory contents.

  Lists a directory's immediate children in UTF-8 name order. Later pages may
  reflect concurrent changes.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    PATH: Absolute UTF-8 path of the directory.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		listDirectoryContentsReq.Parent = &args[0]
		listDirectoryContentsReq.Path = &args[1]

		if listDirectoryContentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDirectoryContentsLimit)
		}
		if listDirectoryContentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDirectoryContentsLimit)
		}
		items := c.ListDirectoryContentsIter(sdkgo.WithPaginationUserAgent(ctx), listDirectoryContentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDirectoryContentsModularOverrides {
		fn(cmd, &listDirectoryContentsReq)
	}

	return cmd
}

// start list-sandboxes command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSandboxesOverrides []func(
	*cobra.Command,
	*sandbox.ListSandboxesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSandboxesModularOverrides []func(
	*cobra.Command,
	*sandboxv1.ListSandboxesRequest,
)

func newListSandboxes(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newListSandboxesLegacy, newListSandboxesModular)
}

func newListSandboxesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSandboxesReq sandbox.ListSandboxesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSandboxesLimit int

	cmd.Flags().IntVar(&listSandboxesReq.PageSize, "page-size", listSandboxesReq.PageSize, `Maximum number of sandboxes to return in one page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSandboxesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSandboxesReq.PageToken, "page-token", listSandboxesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-sandboxes"
	cmd.Short = `*Beta* List sandboxes.`
	cmd.Long = `This command is in Beta and may change without notice.

List sandboxes.

  Lists the sandboxes in the workspace that are visible to the caller, including
  stopped sandboxes. Sandboxes that are being deleted are not returned.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.Sandbox.ListSandboxes(ctx, listSandboxesReq)
		if listSandboxesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSandboxesLimit)
		}
		if listSandboxesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSandboxesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSandboxesOverrides {
		fn(cmd, &listSandboxesReq)
	}

	return cmd
}

func newListSandboxesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSandboxesReq sandboxv1.ListSandboxesRequest
	var listSandboxesLimit int
	flags.PtrVar(cmd.Flags(), &listSandboxesReq.PageSize, "page-size", `Maximum number of sandboxes to return in one page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSandboxesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSandboxesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-sandboxes"
	cmd.Short = `*Beta* List sandboxes.`
	cmd.Long = `This command is in Beta and may change without notice.

List sandboxes.

  Lists the sandboxes in the workspace that are visible to the caller, including
  stopped sandboxes. Sandboxes that are being deleted are not returned.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}

		if listSandboxesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSandboxesLimit)
		}
		if listSandboxesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSandboxesLimit)
		}
		items := c.ListSandboxesIter(sdkgo.WithPaginationUserAgent(ctx), listSandboxesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSandboxesModularOverrides {
		fn(cmd, &listSandboxesReq)
	}

	return cmd
}

// start rename-path command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var renamePathOverrides []func(
	*cobra.Command,
	*sandbox.RenamePathRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var renamePathModularOverrides []func(
	*cobra.Command,
	*sandboxv1.RenamePathRequest,
)

func newRenamePath(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newRenamePathLegacy, newRenamePathModular)
}

func newRenamePathLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var renamePathReq sandbox.RenamePathRequest
	var renamePathJson flags.JsonFlag

	cmd.Flags().Var(&renamePathJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "rename-path PARENT SOURCE DESTINATION"
	cmd.Short = `*Beta* Rename a file or directory.`
	cmd.Long = `This command is in Beta and may change without notice.

Rename a file or directory.

  Renames a file or directory. The destination must not exist and must be on the
  same filesystem.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    SOURCE: Absolute UTF-8 path to move.
    DESTINATION: Exact absolute UTF-8 destination; it must not already exist.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'source', 'destination' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := renamePathJson.Unmarshal(&renamePathReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		renamePathReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			renamePathReq.Source = args[1]
		}
		if !cmd.Flags().Changed("json") {
			renamePathReq.Destination = args[2]
		}

		response, err := w.Sandbox.RenamePath(ctx, renamePathReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range renamePathOverrides {
		fn(cmd, &renamePathReq)
	}

	return cmd
}

func newRenamePathModular() *cobra.Command {
	cmd := &cobra.Command{}

	var renamePathReq sandboxv1.RenamePathRequest
	var renamePathJson flags.JsonFlag

	cmd.Flags().Var(&renamePathJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "rename-path PARENT SOURCE DESTINATION"
	cmd.Short = `*Beta* Rename a file or directory.`
	cmd.Long = `This command is in Beta and may change without notice.

Rename a file or directory.

  Renames a file or directory. The destination must not exist and must be on the
  same filesystem.

  Arguments:
    PARENT: Sandbox resource name, for example sandboxes/my-sandbox.
    SOURCE: Absolute UTF-8 path to move.
    DESTINATION: Exact absolute UTF-8 destination; it must not already exist.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'source', 'destination' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&renamePathJson, &renamePathReq, &climodMapping, "sandbox/v1.RenamePathRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		renamePathReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			renamePathReq.Source = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			renamePathReq.Destination = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if renamePathReq.Destination == nil {
			renamePathReq.Destination = new(string)
		}
		if renamePathReq.Source == nil {
			renamePathReq.Source = new(string)
		}

		response, err := c.RenamePath(ctx, renamePathReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range renamePathModularOverrides {
		fn(cmd, &renamePathReq)
	}

	return cmd
}

// start start-sandbox command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startSandboxOverrides []func(
	*cobra.Command,
	*sandbox.StartSandboxRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startSandboxModularOverrides []func(
	*cobra.Command,
	*sandboxv1.StartSandboxRequest,
)

func newStartSandbox(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newStartSandboxLegacy, newStartSandboxModular)
}

func newStartSandboxLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var startSandboxReq sandbox.StartSandboxRequest

	cmd.Use = "start-sandbox NAME"
	cmd.Short = `*Beta* Start a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Start a sandbox.

  Starts a stopped sandbox with persistence enabled, restoring its home
  directory. Call GetSandbox until the state is SANDBOX_STATE_RUNNING or, if
  startup fails, SANDBOX_STATE_STOPPED.

  Arguments:
    NAME: Resource name of the sandbox to start, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		startSandboxReq.Name = args[0]

		response, err := w.Sandbox.StartSandbox(ctx, startSandboxReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startSandboxOverrides {
		fn(cmd, &startSandboxReq)
	}

	return cmd
}

func newStartSandboxModular() *cobra.Command {
	cmd := &cobra.Command{}

	var startSandboxReq sandboxv1.StartSandboxRequest

	cmd.Use = "start-sandbox NAME"
	cmd.Short = `*Beta* Start a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Start a sandbox.

  Starts a stopped sandbox with persistence enabled, restoring its home
  directory. Call GetSandbox until the state is SANDBOX_STATE_RUNNING or, if
  startup fails, SANDBOX_STATE_STOPPED.

  Arguments:
    NAME: Resource name of the sandbox to start, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		startSandboxReq.Name = &args[0]

		response, err := c.StartSandbox(ctx, startSandboxReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startSandboxModularOverrides {
		fn(cmd, &startSandboxReq)
	}

	return cmd
}

// start stop-sandbox command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var stopSandboxOverrides []func(
	*cobra.Command,
	*sandbox.StopSandboxRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var stopSandboxModularOverrides []func(
	*cobra.Command,
	*sandboxv1.StopSandboxRequest,
)

func newStopSandbox(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "sandbox", newStopSandboxLegacy, newStopSandboxModular)
}

func newStopSandboxLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var stopSandboxReq sandbox.StopSandboxRequest

	cmd.Use = "stop-sandbox NAME"
	cmd.Short = `*Beta* Stop a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Stop a sandbox.

  Stops a sandbox with persistence enabled, preserving its home directory for
  the next start. Other local changes are discarded. Call GetSandbox until the
  state is SANDBOX_STATE_STOPPED. Succeeds if the sandbox is already stopped
  or stopping.

  Arguments:
    NAME: Resource name of the sandbox to stop, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		stopSandboxReq.Name = args[0]

		response, err := w.Sandbox.StopSandbox(ctx, stopSandboxReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range stopSandboxOverrides {
		fn(cmd, &stopSandboxReq)
	}

	return cmd
}

func newStopSandboxModular() *cobra.Command {
	cmd := &cobra.Command{}

	var stopSandboxReq sandboxv1.StopSandboxRequest

	cmd.Use = "stop-sandbox NAME"
	cmd.Short = `*Beta* Stop a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Stop a sandbox.

  Stops a sandbox with persistence enabled, preserving its home directory for
  the next start. Other local changes are discarded. Call GetSandbox until the
  state is SANDBOX_STATE_STOPPED. Succeeds if the sandbox is already stopped
  or stopping.

  Arguments:
    NAME: Resource name of the sandbox to stop, in the form
      sandboxes/{sandbox_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sandboxv1.NewClient)
		if err != nil {
			return err
		}
		stopSandboxReq.Name = &args[0]

		response, err := c.StopSandbox(ctx, stopSandboxReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range stopSandboxModularOverrides {
		fn(cmd, &stopSandboxReq)
	}

	return cmd
}

// start update-sandbox command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSandboxOverrides []func(
	*cobra.Command,
	*sandbox.UpdateSandboxRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSandboxModularOverrides []func(
	*cobra.Command,
	*sandboxv1.UpdateSandboxRequest,
)

func newUpdateSandbox() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSandboxReq sandbox.UpdateSandboxRequest
	updateSandboxReq.Sandbox = sandbox.Sandbox{}
	var updateSandboxJson flags.JsonFlag

	cmd.Flags().Var(&updateSandboxJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateSandboxReq.Sandbox.DisplayName, "display-name", updateSandboxReq.Sandbox.DisplayName, `Human-readable display label for the sandbox.`)
	// TODO: complex arg: metadata
	cmd.Flags().StringVar(&updateSandboxReq.Sandbox.Name, "name", updateSandboxReq.Sandbox.Name, `The sandbox resource name, in the form sandboxes/{sandbox_id}.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-sandbox NAME UPDATE_MASK"
	cmd.Short = `*Beta* Update a sandbox.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a sandbox.

  Updates mutable fields on an existing Sandbox. Allowlisted update_mask paths
  today: display_name, spec.compute.inactivity_timeout. Returns
  INVALID_PARAMETER_VALUE for empty masks or unknown paths; NOT_FOUND if the
  sandbox does not exist.

  Arguments:
    NAME: Resource name of the sandbox to update, in the form
      sandboxes/{sandbox_id}.
    UPDATE_MASK: Field paths to update. Must be a non-empty subset of: - display_name -
      spec.compute.inactivity_timeout Any other path returns
      INVALID_PARAMETER_VALUE.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateSandboxJson.Unmarshal(&updateSandboxReq.Sandbox)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		updateSandboxReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateSandboxReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		response, err := w.Sandbox.UpdateSandbox(ctx, updateSandboxReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSandboxOverrides {
		fn(cmd, &updateSandboxReq)
	}

	return cmd
}

// end service Sandbox
