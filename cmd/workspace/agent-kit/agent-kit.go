// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package agent_kit

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/agentkit"
	agentkitv1 "github.com/databricks/sdk-go/agentkit/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "agent-kit",
	Short:   `*Beta* APIs for managing agent memory and durable session state.`,
	GroupID: "agentbricks",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

APIs for managing agent memory and durable session state. This interface is
  under active development and may change.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newAppendSessionItems(ctx))
	cmd.AddCommand(newClearSessionItems(ctx))
	cmd.AddCommand(newCreateMemory(ctx))
	cmd.AddCommand(newCreateMemoryStore(ctx))
	cmd.AddCommand(newCreateSession(ctx))
	cmd.AddCommand(newCreateSessionStore(ctx))
	cmd.AddCommand(newDeleteMemory(ctx))
	cmd.AddCommand(newDeleteMemoryStore(ctx))
	cmd.AddCommand(newDeleteSession(ctx))
	cmd.AddCommand(newDeleteSessionStore(ctx))
	cmd.AddCommand(newExtractMemories(ctx))
	cmd.AddCommand(newForkSession(ctx))
	cmd.AddCommand(newGetMemory(ctx))
	cmd.AddCommand(newGetMemoryStore(ctx))
	cmd.AddCommand(newGetMemoryStorePermission(ctx))
	cmd.AddCommand(newGetSession(ctx))
	cmd.AddCommand(newGetSessionStore(ctx))
	cmd.AddCommand(newGetSessionStorePermission(ctx))
	cmd.AddCommand(newGrantMemoryStorePermission(ctx))
	cmd.AddCommand(newGrantSessionStorePermission(ctx))
	cmd.AddCommand(newListMemories(ctx))
	cmd.AddCommand(newListMemoryStorePermissions(ctx))
	cmd.AddCommand(newListMemoryStores(ctx))
	cmd.AddCommand(newListSessionItems(ctx))
	cmd.AddCommand(newListSessionStorePermissions(ctx))
	cmd.AddCommand(newListSessionStores(ctx))
	cmd.AddCommand(newListSessions(ctx))
	cmd.AddCommand(newPopSessionItem(ctx))
	cmd.AddCommand(newRevokeMemoryStorePermission(ctx))
	cmd.AddCommand(newRevokeSessionStorePermission(ctx))
	cmd.AddCommand(newSearchMemories(ctx))
	cmd.AddCommand(newUpdateMemory())
	cmd.AddCommand(newUpdateMemoryStore())
	cmd.AddCommand(newUpdateSession())
	cmd.AddCommand(newUpdateSessionStore())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start append-session-items command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var appendSessionItemsOverrides []func(
	*cobra.Command,
	*agentkit.AppendSessionItemsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var appendSessionItemsModularOverrides []func(
	*cobra.Command,
	*agentkitv1.AppendSessionItemsRequest,
)

func newAppendSessionItems(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newAppendSessionItemsLegacy, newAppendSessionItemsModular)
}

func newAppendSessionItemsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var appendSessionItemsReq agentkit.AppendSessionItemsRequest
	var appendSessionItemsJson flags.JsonFlag

	cmd.Flags().Var(&appendSessionItemsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "append-session-items PARENT"
	cmd.Short = `*Beta* Append items to a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Append items to a session.

  Appends items to a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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
			diags := appendSessionItemsJson.Unmarshal(&appendSessionItemsReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		appendSessionItemsReq.Parent = args[0]

		response, err := w.AgentKit.AppendSessionItems(ctx, appendSessionItemsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range appendSessionItemsOverrides {
		fn(cmd, &appendSessionItemsReq)
	}

	return cmd
}

func newAppendSessionItemsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var appendSessionItemsReq agentkitv1.AppendSessionItemsRequest
	var appendSessionItemsJson flags.JsonFlag

	cmd.Flags().Var(&appendSessionItemsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "append-session-items PARENT"
	cmd.Short = `*Beta* Append items to a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Append items to a session.

  Appends items to a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&appendSessionItemsJson, &appendSessionItemsReq, &climodMapping, "agentkit/v1.AppendSessionItemsRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		appendSessionItemsReq.Parent = &args[0]

		response, err := c.AppendSessionItems(ctx, appendSessionItemsReq)
		if err != nil {
			return err
		}
		return sdkgo.Render(ctx, response, sdkgo.RawFields{"session_items": {"data": nil}})
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range appendSessionItemsModularOverrides {
		fn(cmd, &appendSessionItemsReq)
	}

	return cmd
}

// start clear-session-items command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var clearSessionItemsOverrides []func(
	*cobra.Command,
	*agentkit.ClearSessionItemsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var clearSessionItemsModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ClearSessionItemsRequest,
)

func newClearSessionItems(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newClearSessionItemsLegacy, newClearSessionItemsModular)
}

func newClearSessionItemsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var clearSessionItemsReq agentkit.ClearSessionItemsRequest

	cmd.Use = "clear-session-items PARENT"
	cmd.Short = `*Beta* Clear items from a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Clear items from a session.

  Clears all items from a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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

		clearSessionItemsReq.Parent = args[0]

		response, err := w.AgentKit.ClearSessionItems(ctx, clearSessionItemsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range clearSessionItemsOverrides {
		fn(cmd, &clearSessionItemsReq)
	}

	return cmd
}

func newClearSessionItemsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var clearSessionItemsReq agentkitv1.ClearSessionItemsRequest

	cmd.Use = "clear-session-items PARENT"
	cmd.Short = `*Beta* Clear items from a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Clear items from a session.

  Clears all items from a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		clearSessionItemsReq.Parent = &args[0]

		response, err := c.ClearSessionItems(ctx, clearSessionItemsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range clearSessionItemsModularOverrides {
		fn(cmd, &clearSessionItemsReq)
	}

	return cmd
}

// start create-memory command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMemoryOverrides []func(
	*cobra.Command,
	*agentkit.CreateManagedMemoryEntryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMemoryModularOverrides []func(
	*cobra.Command,
	*agentkitv1.CreateManagedMemoryEntryRequest,
)

func newCreateMemory(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newCreateMemoryLegacy, newCreateMemoryModular)
}

func newCreateMemoryLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createMemoryReq agentkit.CreateManagedMemoryEntryRequest
	createMemoryReq.ManagedMemoryEntry = agentkit.ManagedMemoryEntry{}
	var createMemoryJson flags.JsonFlag

	cmd.Flags().Var(&createMemoryJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createMemoryReq.ManagedMemoryEntryId, "managed-memory-entry-id", createMemoryReq.ManagedMemoryEntryId, `Caller-selected memory entry ID.`)
	cmd.Flags().StringVar(&createMemoryReq.ManagedMemoryEntry.Content, "content", createMemoryReq.ManagedMemoryEntry.Content, `Optional free-form memory content.`)
	cmd.Flags().StringVar(&createMemoryReq.ManagedMemoryEntry.Description, "description", createMemoryReq.ManagedMemoryEntry.Description, `Human-readable description of the memory entry.`)
	cmd.Flags().StringVar(&createMemoryReq.ManagedMemoryEntry.Name, "name", createMemoryReq.ManagedMemoryEntry.Name, `Resource name in the form memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.`)
	cmd.Flags().StringVar(&createMemoryReq.ManagedMemoryEntry.SessionId, "session-id", createMemoryReq.ManagedMemoryEntry.SessionId, `Deprecated: memory entries are identified by (actor_id, path).`)
	cmd.Flags().Var(&createMemoryReq.ManagedMemoryEntry.SourceType, "source-type", `Which writer created this entry. Supported values: [MANAGED_MEMORY_ENTRY_SOURCE_TYPE_AGENT, MANAGED_MEMORY_ENTRY_SOURCE_TYPE_DREAMER]`)

	cmd.Use = "create-memory PARENT ACTOR_ID PATH"
	cmd.Short = `*Beta* Create a memory entry.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a memory entry.

  Creates a memory entry using exclusive-create semantics. Callers may choose
  the entry ID; the service generates one when it is omitted. Returns
  ALREADY_EXISTS when an entry with the same actor and path already exists.
  session_id is deprecated and ignored: a created entry is stored without a
  session, and an entry is unique by actor and path.

  Arguments:
    PARENT: Memory store that will contain the entry, in the form
      memory-stores/{managed_memory_store_id}.
    ACTOR_ID: Customer-provided identifier for the actor whose memory this entry
      represents.
    PATH: Absolute, case-sensitive path identifying the entry within its actor and,
      where the deprecated session_id is not ignored, its optional session.
      Paths must begin with / and must not contain empty, . or ..
      segments.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'actor_id', 'path' in your JSON input")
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
			diags := createMemoryJson.Unmarshal(&createMemoryReq.ManagedMemoryEntry)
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
		createMemoryReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createMemoryReq.ManagedMemoryEntry.ActorId = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createMemoryReq.ManagedMemoryEntry.Path = args[2]
		}

		response, err := w.AgentKit.CreateMemory(ctx, createMemoryReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMemoryOverrides {
		fn(cmd, &createMemoryReq)
	}

	return cmd
}

func newCreateMemoryModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createMemoryReq agentkitv1.CreateManagedMemoryEntryRequest
	createMemoryReq.ManagedMemoryEntry = &agentkitv1.ManagedMemoryEntry{}
	var createMemoryJson flags.JsonFlag

	cmd.Flags().Var(&createMemoryJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createMemoryReq.ManagedMemoryEntryId, "managed-memory-entry-id", `Caller-selected memory entry ID.`)
	flags.PtrVar(cmd.Flags(), &createMemoryReq.ManagedMemoryEntry.Content, "content", `Optional free-form memory content.`)
	flags.PtrVar(cmd.Flags(), &createMemoryReq.ManagedMemoryEntry.Description, "description", `Human-readable description of the memory entry.`)
	flags.PtrVar(cmd.Flags(), &createMemoryReq.ManagedMemoryEntry.Name, "name", `Resource name in the form memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.`)
	flags.PtrVar(cmd.Flags(), &createMemoryReq.ManagedMemoryEntry.SessionId, "session-id", `Deprecated: memory entries are identified by (actor_id, path).`)
	flags.EnumVar(cmd.Flags(), &createMemoryReq.ManagedMemoryEntry.SourceType, "source-type", "ManagedMemoryEntrySourceType", `Which writer created this entry. Supported values: [MANAGED_MEMORY_ENTRY_SOURCE_TYPE_AGENT, MANAGED_MEMORY_ENTRY_SOURCE_TYPE_DREAMER]`, "MANAGED_MEMORY_ENTRY_SOURCE_TYPE_AGENT", "MANAGED_MEMORY_ENTRY_SOURCE_TYPE_DREAMER")

	cmd.Use = "create-memory PARENT ACTOR_ID PATH"
	cmd.Short = `*Beta* Create a memory entry.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a memory entry.

  Creates a memory entry using exclusive-create semantics. Callers may choose
  the entry ID; the service generates one when it is omitted. Returns
  ALREADY_EXISTS when an entry with the same actor and path already exists.
  session_id is deprecated and ignored: a created entry is stored without a
  session, and an entry is unique by actor and path.

  Arguments:
    PARENT: Memory store that will contain the entry, in the form
      memory-stores/{managed_memory_store_id}.
    ACTOR_ID: Customer-provided identifier for the actor whose memory this entry
      represents.
    PATH: Absolute, case-sensitive path identifying the entry within its actor and,
      where the deprecated session_id is not ignored, its optional session.
      Paths must begin with / and must not contain empty, . or ..
      segments.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'actor_id', 'path' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createMemoryJson, createMemoryReq.ManagedMemoryEntry, &climodMapping, "agentkit/v1.ManagedMemoryEntry")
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
		createMemoryReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createMemoryReq.ManagedMemoryEntry.ActorId = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createMemoryReq.ManagedMemoryEntry.Path = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createMemoryReq.ManagedMemoryEntry.ActorId == nil {
			createMemoryReq.ManagedMemoryEntry.ActorId = new(string)
		}
		if createMemoryReq.ManagedMemoryEntry.Path == nil {
			createMemoryReq.ManagedMemoryEntry.Path = new(string)
		}

		response, err := c.CreateMemory(ctx, createMemoryReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMemoryModularOverrides {
		fn(cmd, &createMemoryReq)
	}

	return cmd
}

// start create-memory-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMemoryStoreOverrides []func(
	*cobra.Command,
	*agentkit.CreateManagedMemoryStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMemoryStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.CreateManagedMemoryStoreRequest,
)

func newCreateMemoryStore(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newCreateMemoryStoreLegacy, newCreateMemoryStoreModular)
}

func newCreateMemoryStoreLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createMemoryStoreReq agentkit.CreateManagedMemoryStoreRequest
	createMemoryStoreReq.ManagedMemoryStore = agentkit.ManagedMemoryStore{}
	var createMemoryStoreJson flags.JsonFlag

	cmd.Flags().Var(&createMemoryStoreJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createMemoryStoreReq.ManagedMemoryStore.Description, "description", createMemoryStoreReq.ManagedMemoryStore.Description, `Human-readable description of the memory store.`)
	cmd.Flags().StringVar(&createMemoryStoreReq.ManagedMemoryStore.DisplayName, "display-name", createMemoryStoreReq.ManagedMemoryStore.DisplayName, `Deprecated compatibility alias for the caller-provided memory store ID.`)
	// TODO: complex arg: storage_backend

	cmd.Use = "create-memory-store MANAGED_MEMORY_STORE_ID"
	cmd.Short = `*Beta* Create a memory store.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a memory store.

  Creates a memory store in the caller's workspace. Returns ALREADY_EXISTS
  when a store with the requested ID already exists.

  Arguments:
    MANAGED_MEMORY_STORE_ID: Caller-provided, workspace-unique memory store ID. It must be 3-56
      characters, begin with a lowercase letter, contain only lowercase letters,
      digits, and hyphens, and end with a letter or digit. It becomes the last
      segment of the store's name and cannot be changed after creation.`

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
			diags := createMemoryStoreJson.Unmarshal(&createMemoryStoreReq.ManagedMemoryStore)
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
		createMemoryStoreReq.ManagedMemoryStoreId = args[0]

		response, err := w.AgentKit.CreateMemoryStore(ctx, createMemoryStoreReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMemoryStoreOverrides {
		fn(cmd, &createMemoryStoreReq)
	}

	return cmd
}

func newCreateMemoryStoreModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createMemoryStoreReq agentkitv1.CreateManagedMemoryStoreRequest
	createMemoryStoreReq.ManagedMemoryStore = &agentkitv1.ManagedMemoryStore{}
	var createMemoryStoreJson flags.JsonFlag

	cmd.Flags().Var(&createMemoryStoreJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createMemoryStoreReq.ManagedMemoryStore.Description, "description", `Human-readable description of the memory store.`)
	flags.PtrVar(cmd.Flags(), &createMemoryStoreReq.ManagedMemoryStore.DisplayName, "display-name", `Deprecated compatibility alias for the caller-provided memory store ID.`)

	cmd.Use = "create-memory-store MANAGED_MEMORY_STORE_ID"
	cmd.Short = `*Beta* Create a memory store.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a memory store.

  Creates a memory store in the caller's workspace. Returns ALREADY_EXISTS
  when a store with the requested ID already exists.

  Arguments:
    MANAGED_MEMORY_STORE_ID: Caller-provided, workspace-unique memory store ID. It must be 3-56
      characters, begin with a lowercase letter, contain only lowercase letters,
      digits, and hyphens, and end with a letter or digit. It becomes the last
      segment of the store's name and cannot be changed after creation.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createMemoryStoreJson, createMemoryStoreReq.ManagedMemoryStore, &climodMapping, "agentkit/v1.ManagedMemoryStore")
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
		createMemoryStoreReq.ManagedMemoryStoreId = &args[0]

		response, err := c.CreateMemoryStore(ctx, createMemoryStoreReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMemoryStoreModularOverrides {
		fn(cmd, &createMemoryStoreReq)
	}

	return cmd
}

// start create-session command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSessionOverrides []func(
	*cobra.Command,
	*agentkit.CreateSessionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSessionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.CreateSessionRequest,
)

func newCreateSession(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newCreateSessionLegacy, newCreateSessionModular)
}

func newCreateSessionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSessionReq agentkit.CreateSessionRequest
	createSessionReq.Session = agentkit.Session{}
	var createSessionJson flags.JsonFlag

	cmd.Flags().Var(&createSessionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSessionReq.SessionId, "session-id", createSessionReq.SessionId, `Optional caller-selected session ID.`)
	// TODO: map via StringToStringVar: metadata
	cmd.Flags().StringVar(&createSessionReq.Session.ParentSessionId, "parent-session-id", createSessionReq.Session.ParentSessionId, `Immediate parent session ID.`)

	cmd.Use = "create-session PARENT ACTOR_ID"
	cmd.Short = `*Beta* Create a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a session.

  Creates a session within a session store.

  Arguments:
    PARENT: Resource name of the containing session store, in the form
      session-stores/{session_store_id}.
    ACTOR_ID: Opaque caller-provided identifier for the application actor associated
      with the session.

      This is application data and has no Databricks authentication or
      authorization semantics. Use the same value as the Managed Memory Entry
      actor_id when storing memories associated with this actor. Every session
      must set it. A child session must use the same value as its parent.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'actor_id' in your JSON input")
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
			diags := createSessionJson.Unmarshal(&createSessionReq.Session)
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
		createSessionReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createSessionReq.Session.ActorId = args[1]
		}

		response, err := w.AgentKit.CreateSession(ctx, createSessionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSessionOverrides {
		fn(cmd, &createSessionReq)
	}

	return cmd
}

func newCreateSessionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSessionReq agentkitv1.CreateSessionRequest
	createSessionReq.Session = &agentkitv1.Session{}
	var createSessionJson flags.JsonFlag

	cmd.Flags().Var(&createSessionJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSessionReq.SessionId, "session-id", `Optional caller-selected session ID.`)
	flags.PtrVar(cmd.Flags(), &createSessionReq.Session.ParentSessionId, "parent-session-id", `Immediate parent session ID.`)

	cmd.Use = "create-session PARENT ACTOR_ID"
	cmd.Short = `*Beta* Create a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a session.

  Creates a session within a session store.

  Arguments:
    PARENT: Resource name of the containing session store, in the form
      session-stores/{session_store_id}.
    ACTOR_ID: Opaque caller-provided identifier for the application actor associated
      with the session.

      This is application data and has no Databricks authentication or
      authorization semantics. Use the same value as the Managed Memory Entry
      actor_id when storing memories associated with this actor. Every session
      must set it. A child session must use the same value as its parent.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'actor_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSessionJson, createSessionReq.Session, &climodMapping, "agentkit/v1.Session")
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
		createSessionReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createSessionReq.Session.ActorId = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createSessionReq.Session.ActorId == nil {
			createSessionReq.Session.ActorId = new(string)
		}

		response, err := c.CreateSession(ctx, createSessionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSessionModularOverrides {
		fn(cmd, &createSessionReq)
	}

	return cmd
}

// start create-session-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSessionStoreOverrides []func(
	*cobra.Command,
	*agentkit.CreateSessionStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSessionStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.CreateSessionStoreRequest,
)

func newCreateSessionStore(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newCreateSessionStoreLegacy, newCreateSessionStoreModular)
}

func newCreateSessionStoreLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSessionStoreReq agentkit.CreateSessionStoreRequest
	createSessionStoreReq.SessionStore = agentkit.SessionStore{}
	var createSessionStoreJson flags.JsonFlag

	cmd.Flags().Var(&createSessionStoreJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSessionStoreReq.SessionStore.Description, "description", createSessionStoreReq.SessionStore.Description, `Human-readable description of the session store.`)
	// TODO: map via StringToStringVar: metadata

	cmd.Use = "create-session-store SESSION_STORE_ID"
	cmd.Short = `*Beta* Create a session store.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a session store.

  Creates a session store.

  Arguments:
    SESSION_STORE_ID: Caller-provided, workspace-unique session store ID. It must be 3-55
      characters, begin with a lowercase letter, and contain only lowercase
      letters, digits, and hyphens.`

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
			diags := createSessionStoreJson.Unmarshal(&createSessionStoreReq.SessionStore)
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
		createSessionStoreReq.SessionStoreId = args[0]

		response, err := w.AgentKit.CreateSessionStore(ctx, createSessionStoreReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSessionStoreOverrides {
		fn(cmd, &createSessionStoreReq)
	}

	return cmd
}

func newCreateSessionStoreModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSessionStoreReq agentkitv1.CreateSessionStoreRequest
	createSessionStoreReq.SessionStore = &agentkitv1.SessionStore{}
	var createSessionStoreJson flags.JsonFlag

	cmd.Flags().Var(&createSessionStoreJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSessionStoreReq.SessionStore.Description, "description", `Human-readable description of the session store.`)

	cmd.Use = "create-session-store SESSION_STORE_ID"
	cmd.Short = `*Beta* Create a session store.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a session store.

  Creates a session store.

  Arguments:
    SESSION_STORE_ID: Caller-provided, workspace-unique session store ID. It must be 3-55
      characters, begin with a lowercase letter, and contain only lowercase
      letters, digits, and hyphens.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSessionStoreJson, createSessionStoreReq.SessionStore, &climodMapping, "agentkit/v1.SessionStore")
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
		createSessionStoreReq.SessionStoreId = &args[0]

		response, err := c.CreateSessionStore(ctx, createSessionStoreReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSessionStoreModularOverrides {
		fn(cmd, &createSessionStoreReq)
	}

	return cmd
}

// start delete-memory command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMemoryOverrides []func(
	*cobra.Command,
	*agentkit.DeleteManagedMemoryEntryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMemoryModularOverrides []func(
	*cobra.Command,
	*agentkitv1.DeleteManagedMemoryEntryRequest,
)

func newDeleteMemory(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newDeleteMemoryLegacy, newDeleteMemoryModular)
}

func newDeleteMemoryLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMemoryReq agentkit.DeleteManagedMemoryEntryRequest

	cmd.Use = "delete-memory NAME"
	cmd.Short = `*Beta* Delete a memory entry by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a memory entry by resource name.

  Deletes a memory entry by resource name. Returns NOT_FOUND when the entry
  does not exist in the caller's workspace. The entry stops appearing in Get,
  List and Search. In a store that records memory history, the versions written
  before the delete, including their content, stay readable through
  ListMemoryChanges and GetMemoryChange to anyone who can read the store,
  until the store itself is deleted.

  Arguments:
    NAME: Resource name in the form
      memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.`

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

		deleteMemoryReq.Name = args[0]

		err = w.AgentKit.DeleteMemory(ctx, deleteMemoryReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMemoryOverrides {
		fn(cmd, &deleteMemoryReq)
	}

	return cmd
}

func newDeleteMemoryModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMemoryReq agentkitv1.DeleteManagedMemoryEntryRequest

	cmd.Use = "delete-memory NAME"
	cmd.Short = `*Beta* Delete a memory entry by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a memory entry by resource name.

  Deletes a memory entry by resource name. Returns NOT_FOUND when the entry
  does not exist in the caller's workspace. The entry stops appearing in Get,
  List and Search. In a store that records memory history, the versions written
  before the delete, including their content, stay readable through
  ListMemoryChanges and GetMemoryChange to anyone who can read the store,
  until the store itself is deleted.

  Arguments:
    NAME: Resource name in the form
      memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		deleteMemoryReq.Name = &args[0]

		err = c.DeleteMemory(ctx, deleteMemoryReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMemoryModularOverrides {
		fn(cmd, &deleteMemoryReq)
	}

	return cmd
}

// start delete-memory-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMemoryStoreOverrides []func(
	*cobra.Command,
	*agentkit.DeleteManagedMemoryStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMemoryStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.DeleteManagedMemoryStoreRequest,
)

func newDeleteMemoryStore(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newDeleteMemoryStoreLegacy, newDeleteMemoryStoreModular)
}

func newDeleteMemoryStoreLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMemoryStoreReq agentkit.DeleteManagedMemoryStoreRequest

	cmd.Use = "delete-memory-store NAME"
	cmd.Short = `*Beta* Delete a memory store by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a memory store by resource name.

  Deletes a memory store by resource name. Deleting a store also deletes all of
  its memory entries, and its ID becomes available for reuse. Returns
  NOT_FOUND when the store does not exist in the caller's workspace.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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

		deleteMemoryStoreReq.Name = args[0]

		err = w.AgentKit.DeleteMemoryStore(ctx, deleteMemoryStoreReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMemoryStoreOverrides {
		fn(cmd, &deleteMemoryStoreReq)
	}

	return cmd
}

func newDeleteMemoryStoreModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMemoryStoreReq agentkitv1.DeleteManagedMemoryStoreRequest

	cmd.Use = "delete-memory-store NAME"
	cmd.Short = `*Beta* Delete a memory store by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a memory store by resource name.

  Deletes a memory store by resource name. Deleting a store also deletes all of
  its memory entries, and its ID becomes available for reuse. Returns
  NOT_FOUND when the store does not exist in the caller's workspace.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		deleteMemoryStoreReq.Name = &args[0]

		err = c.DeleteMemoryStore(ctx, deleteMemoryStoreReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMemoryStoreModularOverrides {
		fn(cmd, &deleteMemoryStoreReq)
	}

	return cmd
}

// start delete-session command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSessionOverrides []func(
	*cobra.Command,
	*agentkit.DeleteSessionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSessionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.DeleteSessionRequest,
)

func newDeleteSession(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newDeleteSessionLegacy, newDeleteSessionModular)
}

func newDeleteSessionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSessionReq agentkit.DeleteSessionRequest

	cmd.Use = "delete-session NAME"
	cmd.Short = `*Beta* Delete a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a session.

  Deletes a session, its items, and any descendant sessions recursively.
  Independently retained memory is not deleted.

  Arguments:
    NAME: Resource name in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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

		deleteSessionReq.Name = args[0]

		err = w.AgentKit.DeleteSession(ctx, deleteSessionReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSessionOverrides {
		fn(cmd, &deleteSessionReq)
	}

	return cmd
}

func newDeleteSessionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSessionReq agentkitv1.DeleteSessionRequest

	cmd.Use = "delete-session NAME"
	cmd.Short = `*Beta* Delete a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a session.

  Deletes a session, its items, and any descendant sessions recursively.
  Independently retained memory is not deleted.

  Arguments:
    NAME: Resource name in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		deleteSessionReq.Name = &args[0]

		err = c.DeleteSession(ctx, deleteSessionReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSessionModularOverrides {
		fn(cmd, &deleteSessionReq)
	}

	return cmd
}

// start delete-session-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSessionStoreOverrides []func(
	*cobra.Command,
	*agentkit.DeleteSessionStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSessionStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.DeleteSessionStoreRequest,
)

func newDeleteSessionStore(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newDeleteSessionStoreLegacy, newDeleteSessionStoreModular)
}

func newDeleteSessionStoreLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSessionStoreReq agentkit.DeleteSessionStoreRequest

	cmd.Use = "delete-session-store NAME"
	cmd.Short = `*Beta* Delete a session store.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a session store.

  Deletes a session store, its sessions and items, and its service-managed
  storage. Memory entries retained by a separate Memory Store are not deleted.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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

		deleteSessionStoreReq.Name = args[0]

		err = w.AgentKit.DeleteSessionStore(ctx, deleteSessionStoreReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSessionStoreOverrides {
		fn(cmd, &deleteSessionStoreReq)
	}

	return cmd
}

func newDeleteSessionStoreModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSessionStoreReq agentkitv1.DeleteSessionStoreRequest

	cmd.Use = "delete-session-store NAME"
	cmd.Short = `*Beta* Delete a session store.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a session store.

  Deletes a session store, its sessions and items, and its service-managed
  storage. Memory entries retained by a separate Memory Store are not deleted.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		deleteSessionStoreReq.Name = &args[0]

		err = c.DeleteSessionStore(ctx, deleteSessionStoreReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSessionStoreModularOverrides {
		fn(cmd, &deleteSessionStoreReq)
	}

	return cmd
}

// start extract-memories command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var extractMemoriesOverrides []func(
	*cobra.Command,
	*agentkit.ExtractMemoriesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var extractMemoriesModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ExtractMemoriesRequest,
)

func newExtractMemories(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newExtractMemoriesLegacy, newExtractMemoriesModular)
}

func newExtractMemoriesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var extractMemoriesReq agentkit.ExtractMemoriesRequest
	var extractMemoriesJson flags.JsonFlag

	cmd.Flags().Var(&extractMemoriesJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&extractMemoriesReq.DryRun, "dry-run", extractMemoriesReq.DryRun, `When true, extract and return the entries without writing them to the memory store.`)
	cmd.Flags().StringVar(&extractMemoriesReq.Instructions, "instructions", extractMemoriesReq.Instructions, `Instructions steering what is extracted from the session.`)

	cmd.Use = "extract-memories SESSION_STORE SESSION_ID MEMORY_STORE"
	cmd.Short = `*Beta* Extract memories from a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Extract memories from a session.

  Synchronously extracts memories from a single session into the given memory
  store, returning the entries that were written.

  Arguments:
    SESSION_STORE: Session store containing the session, in the form
      session-stores/{session_store_id}.
    SESSION_ID: Identifier of the session whose transcript is distilled into memories.
    MEMORY_STORE: Memory store the extracted entries are written to, in the form
      memory-stores/{managed_memory_store_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SESSION_STORE, SESSION_ID as positional arguments. Provide 'memory_store' in your JSON input")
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
			diags := extractMemoriesJson.Unmarshal(&extractMemoriesReq)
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
		extractMemoriesReq.SessionStore = args[0]
		extractMemoriesReq.SessionId = args[1]
		if !cmd.Flags().Changed("json") {
			extractMemoriesReq.MemoryStore = args[2]
		}

		response, err := w.AgentKit.ExtractMemories(ctx, extractMemoriesReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range extractMemoriesOverrides {
		fn(cmd, &extractMemoriesReq)
	}

	return cmd
}

func newExtractMemoriesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var extractMemoriesReq agentkitv1.ExtractMemoriesRequest
	var extractMemoriesJson flags.JsonFlag

	cmd.Flags().Var(&extractMemoriesJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &extractMemoriesReq.DryRun, "dry-run", `When true, extract and return the entries without writing them to the memory store.`)
	flags.PtrVar(cmd.Flags(), &extractMemoriesReq.Instructions, "instructions", `Instructions steering what is extracted from the session.`)

	cmd.Use = "extract-memories SESSION_STORE SESSION_ID MEMORY_STORE"
	cmd.Short = `*Beta* Extract memories from a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Extract memories from a session.

  Synchronously extracts memories from a single session into the given memory
  store, returning the entries that were written.

  Arguments:
    SESSION_STORE: Session store containing the session, in the form
      session-stores/{session_store_id}.
    SESSION_ID: Identifier of the session whose transcript is distilled into memories.
    MEMORY_STORE: Memory store the extracted entries are written to, in the form
      memory-stores/{managed_memory_store_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SESSION_STORE, SESSION_ID as positional arguments. Provide 'memory_store' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&extractMemoriesJson, &extractMemoriesReq, &climodMapping, "agentkit/v1.ExtractMemoriesRequest")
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
		extractMemoriesReq.SessionStore = &args[0]
		extractMemoriesReq.SessionId = &args[1]
		if !cmd.Flags().Changed("json") {
			extractMemoriesReq.MemoryStore = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if extractMemoriesReq.MemoryStore == nil {
			extractMemoriesReq.MemoryStore = new(string)
		}

		response, err := c.ExtractMemories(ctx, extractMemoriesReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range extractMemoriesModularOverrides {
		fn(cmd, &extractMemoriesReq)
	}

	return cmd
}

// start fork-session command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var forkSessionOverrides []func(
	*cobra.Command,
	*agentkit.ForkSessionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var forkSessionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ForkSessionRequest,
)

func newForkSession(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newForkSessionLegacy, newForkSessionModular)
}

func newForkSessionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var forkSessionReq agentkit.ForkSessionRequest
	var forkSessionJson flags.JsonFlag

	cmd.Flags().Var(&forkSessionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: map via StringToStringVar: metadata
	cmd.Flags().StringVar(&forkSessionReq.SessionId, "session-id", forkSessionReq.SessionId, `Optional unique ID for the forked session.`)
	cmd.Flags().StringVar(&forkSessionReq.UpToItemId, "up-to-item-id", forkSessionReq.UpToItemId, `Optional last item ID to copy through, inclusively.`)

	cmd.Use = "fork-session PARENT SOURCE_SESSION_ID ACTOR_ID"
	cmd.Short = `*Beta* Fork a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Fork a session.

  Forks a session into an independent top-level copy. Copied items receive new
  IDs but keep their original create_time.

  Arguments:
    PARENT: Resource name of the containing session store, in the form
      session-stores/{session_store_id}.
    SOURCE_SESSION_ID: ID of the session to copy.
    ACTOR_ID: Opaque caller-provided identifier for the application actor associated
      with the forked session.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'source_session_id', 'actor_id' in your JSON input")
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
			diags := forkSessionJson.Unmarshal(&forkSessionReq)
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
		forkSessionReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			forkSessionReq.SourceSessionId = args[1]
		}
		if !cmd.Flags().Changed("json") {
			forkSessionReq.ActorId = args[2]
		}

		response, err := w.AgentKit.ForkSession(ctx, forkSessionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range forkSessionOverrides {
		fn(cmd, &forkSessionReq)
	}

	return cmd
}

func newForkSessionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var forkSessionReq agentkitv1.ForkSessionRequest
	var forkSessionJson flags.JsonFlag

	cmd.Flags().Var(&forkSessionJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &forkSessionReq.SessionId, "session-id", `Optional unique ID for the forked session.`)
	flags.PtrVar(cmd.Flags(), &forkSessionReq.UpToItemId, "up-to-item-id", `Optional last item ID to copy through, inclusively.`)

	cmd.Use = "fork-session PARENT SOURCE_SESSION_ID ACTOR_ID"
	cmd.Short = `*Beta* Fork a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Fork a session.

  Forks a session into an independent top-level copy. Copied items receive new
  IDs but keep their original create_time.

  Arguments:
    PARENT: Resource name of the containing session store, in the form
      session-stores/{session_store_id}.
    SOURCE_SESSION_ID: ID of the session to copy.
    ACTOR_ID: Opaque caller-provided identifier for the application actor associated
      with the forked session.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'source_session_id', 'actor_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&forkSessionJson, &forkSessionReq, &climodMapping, "agentkit/v1.ForkSessionRequest")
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
		forkSessionReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			forkSessionReq.SourceSessionId = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			forkSessionReq.ActorId = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if forkSessionReq.ActorId == nil {
			forkSessionReq.ActorId = new(string)
		}
		if forkSessionReq.SourceSessionId == nil {
			forkSessionReq.SourceSessionId = new(string)
		}

		response, err := c.ForkSession(ctx, forkSessionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range forkSessionModularOverrides {
		fn(cmd, &forkSessionReq)
	}

	return cmd
}

// start get-memory command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMemoryOverrides []func(
	*cobra.Command,
	*agentkit.GetManagedMemoryEntryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMemoryModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GetManagedMemoryEntryRequest,
)

func newGetMemory(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGetMemoryLegacy, newGetMemoryModular)
}

func newGetMemoryLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMemoryReq agentkit.GetManagedMemoryEntryRequest

	cmd.Flags().Var(&getMemoryReq.View, "view", `Controls whether the response includes memory content. Supported values: [MANAGED_MEMORY_ENTRY_VIEW_BASIC, MANAGED_MEMORY_ENTRY_VIEW_FULL]`)

	cmd.Use = "get-memory NAME"
	cmd.Short = `*Beta* Get a memory entry by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a memory entry by resource name.

  Retrieves a memory entry by resource name. Returns NOT_FOUND when the entry
  does not exist in the caller's workspace.

  Arguments:
    NAME: Resource name in the form
      memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.`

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

		getMemoryReq.Name = args[0]

		response, err := w.AgentKit.GetMemory(ctx, getMemoryReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMemoryOverrides {
		fn(cmd, &getMemoryReq)
	}

	return cmd
}

func newGetMemoryModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMemoryReq agentkitv1.GetManagedMemoryEntryRequest
	flags.EnumVar(cmd.Flags(), &getMemoryReq.View, "view", "ManagedMemoryEntryView", `Controls whether the response includes memory content. Supported values: [MANAGED_MEMORY_ENTRY_VIEW_BASIC, MANAGED_MEMORY_ENTRY_VIEW_FULL]`, "MANAGED_MEMORY_ENTRY_VIEW_BASIC", "MANAGED_MEMORY_ENTRY_VIEW_FULL")

	cmd.Use = "get-memory NAME"
	cmd.Short = `*Beta* Get a memory entry by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a memory entry by resource name.

  Retrieves a memory entry by resource name. Returns NOT_FOUND when the entry
  does not exist in the caller's workspace.

  Arguments:
    NAME: Resource name in the form
      memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		getMemoryReq.Name = &args[0]

		response, err := c.GetMemory(ctx, getMemoryReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMemoryModularOverrides {
		fn(cmd, &getMemoryReq)
	}

	return cmd
}

// start get-memory-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMemoryStoreOverrides []func(
	*cobra.Command,
	*agentkit.GetManagedMemoryStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMemoryStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GetManagedMemoryStoreRequest,
)

func newGetMemoryStore(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGetMemoryStoreLegacy, newGetMemoryStoreModular)
}

func newGetMemoryStoreLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMemoryStoreReq agentkit.GetManagedMemoryStoreRequest

	cmd.Use = "get-memory-store NAME"
	cmd.Short = `*Beta* Get a memory store by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a memory store by resource name.

  Retrieves a memory store by resource name. Returns NOT_FOUND when the store
  does not exist in the caller's workspace.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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

		getMemoryStoreReq.Name = args[0]

		response, err := w.AgentKit.GetMemoryStore(ctx, getMemoryStoreReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMemoryStoreOverrides {
		fn(cmd, &getMemoryStoreReq)
	}

	return cmd
}

func newGetMemoryStoreModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMemoryStoreReq agentkitv1.GetManagedMemoryStoreRequest

	cmd.Use = "get-memory-store NAME"
	cmd.Short = `*Beta* Get a memory store by resource name.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a memory store by resource name.

  Retrieves a memory store by resource name. Returns NOT_FOUND when the store
  does not exist in the caller's workspace.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		getMemoryStoreReq.Name = &args[0]

		response, err := c.GetMemoryStore(ctx, getMemoryStoreReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMemoryStoreModularOverrides {
		fn(cmd, &getMemoryStoreReq)
	}

	return cmd
}

// start get-memory-store-permission command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMemoryStorePermissionOverrides []func(
	*cobra.Command,
	*agentkit.GetMemoryStorePermissionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMemoryStorePermissionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GetMemoryStorePermissionRequest,
)

func newGetMemoryStorePermission(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGetMemoryStorePermissionLegacy, newGetMemoryStorePermissionModular)
}

func newGetMemoryStorePermissionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMemoryStorePermissionReq agentkit.GetMemoryStorePermissionRequest

	cmd.Use = "get-memory-store-permission NAME"
	cmd.Short = `*Beta* Get memory store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Get memory store permission.

  Retrieves the current caller's effective memory store permission. Returns
  PERMISSION_LEVEL_UNSPECIFIED when the caller has no access.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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

		getMemoryStorePermissionReq.Name = args[0]

		response, err := w.AgentKit.GetMemoryStorePermission(ctx, getMemoryStorePermissionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMemoryStorePermissionOverrides {
		fn(cmd, &getMemoryStorePermissionReq)
	}

	return cmd
}

func newGetMemoryStorePermissionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMemoryStorePermissionReq agentkitv1.GetMemoryStorePermissionRequest

	cmd.Use = "get-memory-store-permission NAME"
	cmd.Short = `*Beta* Get memory store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Get memory store permission.

  Retrieves the current caller's effective memory store permission. Returns
  PERMISSION_LEVEL_UNSPECIFIED when the caller has no access.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		getMemoryStorePermissionReq.Name = &args[0]

		response, err := c.GetMemoryStorePermission(ctx, getMemoryStorePermissionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMemoryStorePermissionModularOverrides {
		fn(cmd, &getMemoryStorePermissionReq)
	}

	return cmd
}

// start get-session command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSessionOverrides []func(
	*cobra.Command,
	*agentkit.GetSessionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSessionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GetSessionRequest,
)

func newGetSession(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGetSessionLegacy, newGetSessionModular)
}

func newGetSessionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSessionReq agentkit.GetSessionRequest

	cmd.Use = "get-session NAME"
	cmd.Short = `*Beta* Get a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a session.

  Gets a session by resource name.

  Arguments:
    NAME: Resource name in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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

		getSessionReq.Name = args[0]

		response, err := w.AgentKit.GetSession(ctx, getSessionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSessionOverrides {
		fn(cmd, &getSessionReq)
	}

	return cmd
}

func newGetSessionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSessionReq agentkitv1.GetSessionRequest

	cmd.Use = "get-session NAME"
	cmd.Short = `*Beta* Get a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a session.

  Gets a session by resource name.

  Arguments:
    NAME: Resource name in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		getSessionReq.Name = &args[0]

		response, err := c.GetSession(ctx, getSessionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSessionModularOverrides {
		fn(cmd, &getSessionReq)
	}

	return cmd
}

// start get-session-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSessionStoreOverrides []func(
	*cobra.Command,
	*agentkit.GetSessionStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSessionStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GetSessionStoreRequest,
)

func newGetSessionStore(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGetSessionStoreLegacy, newGetSessionStoreModular)
}

func newGetSessionStoreLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSessionStoreReq agentkit.GetSessionStoreRequest

	cmd.Use = "get-session-store NAME"
	cmd.Short = `*Beta* Get a session store.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a session store.

  Gets a session store by resource name.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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

		getSessionStoreReq.Name = args[0]

		response, err := w.AgentKit.GetSessionStore(ctx, getSessionStoreReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSessionStoreOverrides {
		fn(cmd, &getSessionStoreReq)
	}

	return cmd
}

func newGetSessionStoreModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSessionStoreReq agentkitv1.GetSessionStoreRequest

	cmd.Use = "get-session-store NAME"
	cmd.Short = `*Beta* Get a session store.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a session store.

  Gets a session store by resource name.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		getSessionStoreReq.Name = &args[0]

		response, err := c.GetSessionStore(ctx, getSessionStoreReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSessionStoreModularOverrides {
		fn(cmd, &getSessionStoreReq)
	}

	return cmd
}

// start get-session-store-permission command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSessionStorePermissionOverrides []func(
	*cobra.Command,
	*agentkit.GetSessionStorePermissionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSessionStorePermissionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GetSessionStorePermissionRequest,
)

func newGetSessionStorePermission(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGetSessionStorePermissionLegacy, newGetSessionStorePermissionModular)
}

func newGetSessionStorePermissionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSessionStorePermissionReq agentkit.GetSessionStorePermissionRequest

	cmd.Use = "get-session-store-permission NAME"
	cmd.Short = `*Beta* Get session store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Get session store permission.

  Retrieves the current caller's effective session store permission. Returns
  PERMISSION_LEVEL_UNSPECIFIED when the caller has no access.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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

		getSessionStorePermissionReq.Name = args[0]

		response, err := w.AgentKit.GetSessionStorePermission(ctx, getSessionStorePermissionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSessionStorePermissionOverrides {
		fn(cmd, &getSessionStorePermissionReq)
	}

	return cmd
}

func newGetSessionStorePermissionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSessionStorePermissionReq agentkitv1.GetSessionStorePermissionRequest

	cmd.Use = "get-session-store-permission NAME"
	cmd.Short = `*Beta* Get session store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Get session store permission.

  Retrieves the current caller's effective session store permission. Returns
  PERMISSION_LEVEL_UNSPECIFIED when the caller has no access.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		getSessionStorePermissionReq.Name = &args[0]

		response, err := c.GetSessionStorePermission(ctx, getSessionStorePermissionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSessionStorePermissionModularOverrides {
		fn(cmd, &getSessionStorePermissionReq)
	}

	return cmd
}

// start grant-memory-store-permission command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var grantMemoryStorePermissionOverrides []func(
	*cobra.Command,
	*agentkit.GrantMemoryStorePermissionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var grantMemoryStorePermissionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GrantMemoryStorePermissionRequest,
)

func newGrantMemoryStorePermission(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGrantMemoryStorePermissionLegacy, newGrantMemoryStorePermissionModular)
}

func newGrantMemoryStorePermissionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var grantMemoryStorePermissionReq agentkit.GrantMemoryStorePermissionRequest
	var grantMemoryStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&grantMemoryStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "grant-memory-store-permission NAME"
	cmd.Short = `*Beta* Grant memory store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Grant memory store permission.

  Grants a READ or WRITE permission on a memory store to a principal. Only the
  owner or a workspace admin may grant permissions.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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
			diags := grantMemoryStorePermissionJson.Unmarshal(&grantMemoryStorePermissionReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		grantMemoryStorePermissionReq.Name = args[0]

		response, err := w.AgentKit.GrantMemoryStorePermission(ctx, grantMemoryStorePermissionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range grantMemoryStorePermissionOverrides {
		fn(cmd, &grantMemoryStorePermissionReq)
	}

	return cmd
}

func newGrantMemoryStorePermissionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var grantMemoryStorePermissionReq agentkitv1.GrantMemoryStorePermissionRequest
	var grantMemoryStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&grantMemoryStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "grant-memory-store-permission NAME"
	cmd.Short = `*Beta* Grant memory store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Grant memory store permission.

  Grants a READ or WRITE permission on a memory store to a principal. Only the
  owner or a workspace admin may grant permissions.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&grantMemoryStorePermissionJson, &grantMemoryStorePermissionReq, &climodMapping, "agentkit/v1.GrantMemoryStorePermissionRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		grantMemoryStorePermissionReq.Name = &args[0]

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if grantMemoryStorePermissionReq.Principal == nil {
			grantMemoryStorePermissionReq.Principal = new(agentkitv1.StorePrincipal)
		}

		response, err := c.GrantMemoryStorePermission(ctx, grantMemoryStorePermissionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range grantMemoryStorePermissionModularOverrides {
		fn(cmd, &grantMemoryStorePermissionReq)
	}

	return cmd
}

// start grant-session-store-permission command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var grantSessionStorePermissionOverrides []func(
	*cobra.Command,
	*agentkit.GrantSessionStorePermissionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var grantSessionStorePermissionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.GrantSessionStorePermissionRequest,
)

func newGrantSessionStorePermission(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newGrantSessionStorePermissionLegacy, newGrantSessionStorePermissionModular)
}

func newGrantSessionStorePermissionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var grantSessionStorePermissionReq agentkit.GrantSessionStorePermissionRequest
	var grantSessionStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&grantSessionStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "grant-session-store-permission NAME"
	cmd.Short = `*Beta* Grant session store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Grant session store permission.

  Grants a READ or WRITE permission on a session store to a principal. Only the
  owner or a workspace admin may grant permissions.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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
			diags := grantSessionStorePermissionJson.Unmarshal(&grantSessionStorePermissionReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		grantSessionStorePermissionReq.Name = args[0]

		response, err := w.AgentKit.GrantSessionStorePermission(ctx, grantSessionStorePermissionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range grantSessionStorePermissionOverrides {
		fn(cmd, &grantSessionStorePermissionReq)
	}

	return cmd
}

func newGrantSessionStorePermissionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var grantSessionStorePermissionReq agentkitv1.GrantSessionStorePermissionRequest
	var grantSessionStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&grantSessionStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "grant-session-store-permission NAME"
	cmd.Short = `*Beta* Grant session store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Grant session store permission.

  Grants a READ or WRITE permission on a session store to a principal. Only the
  owner or a workspace admin may grant permissions.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&grantSessionStorePermissionJson, &grantSessionStorePermissionReq, &climodMapping, "agentkit/v1.GrantSessionStorePermissionRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		grantSessionStorePermissionReq.Name = &args[0]

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if grantSessionStorePermissionReq.Principal == nil {
			grantSessionStorePermissionReq.Principal = new(agentkitv1.StorePrincipal)
		}

		response, err := c.GrantSessionStorePermission(ctx, grantSessionStorePermissionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range grantSessionStorePermissionModularOverrides {
		fn(cmd, &grantSessionStorePermissionReq)
	}

	return cmd
}

// start list-memories command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMemoriesOverrides []func(
	*cobra.Command,
	*agentkit.ListManagedMemoryEntriesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMemoriesModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ListManagedMemoryEntriesRequest,
)

func newListMemories(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newListMemoriesLegacy, newListMemoriesModular)
}

func newListMemoriesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listMemoriesReq agentkit.ListManagedMemoryEntriesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listMemoriesLimit int

	cmd.Flags().IntVar(&listMemoriesReq.PageSize, "page-size", listMemoriesReq.PageSize, `Maximum number of entries to return.`)
	cmd.Flags().StringVar(&listMemoriesReq.PathPrefix, "path-prefix", listMemoriesReq.PathPrefix, `Optional path prefix used to restrict entries within the actor partition.`)
	cmd.Flags().StringVar(&listMemoriesReq.SessionId, "session-id", listMemoriesReq.SessionId, `Deprecated: ignored where the service ignores session_id.`)
	cmd.Flags().Var(&listMemoriesReq.View, "view", `Controls whether each returned entry includes memory content. Supported values: [MANAGED_MEMORY_ENTRY_VIEW_BASIC, MANAGED_MEMORY_ENTRY_VIEW_FULL]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMemoriesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listMemoriesReq.PageToken, "page-token", listMemoriesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-memories PARENT ACTOR_ID"
	cmd.Short = `*Beta* List memory entries.`
	cmd.Long = `This command is in Beta and may change without notice.

List memory entries.

  Lists memory entries for one actor. An exact path returns the actor's
  entries at that path, ignoring session metadata. Otherwise, path_prefix
  restricts the actor partition. Where the deprecated session_id is ignored,
  each returned entry is the newest for its actor and path. view controls
  whether each returned entry includes memory content.

  Arguments:
    PARENT: Memory store whose entries are listed, in the form
      memory-stores/{managed_memory_store_id}.
    ACTOR_ID: Customer-provided identifier for the actor whose entries are listed.`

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

		listMemoriesReq.Parent = args[0]
		listMemoriesReq.ActorId = args[1]

		response := w.AgentKit.ListMemories(ctx, listMemoriesReq)
		if listMemoriesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMemoriesLimit)
		}
		if listMemoriesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMemoriesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMemoriesOverrides {
		fn(cmd, &listMemoriesReq)
	}

	return cmd
}

func newListMemoriesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listMemoriesReq agentkitv1.ListManagedMemoryEntriesRequest
	var listMemoriesLimit int
	flags.PtrVar(cmd.Flags(), &listMemoriesReq.PageSize, "page-size", `Maximum number of entries to return.`)
	flags.PtrVar(cmd.Flags(), &listMemoriesReq.PathPrefix, "path-prefix", `Optional path prefix used to restrict entries within the actor partition.`)
	flags.PtrVar(cmd.Flags(), &listMemoriesReq.SessionId, "session-id", `Deprecated: ignored where the service ignores session_id.`)
	flags.EnumVar(cmd.Flags(), &listMemoriesReq.View, "view", "ManagedMemoryEntryView", `Controls whether each returned entry includes memory content. Supported values: [MANAGED_MEMORY_ENTRY_VIEW_BASIC, MANAGED_MEMORY_ENTRY_VIEW_FULL]`, "MANAGED_MEMORY_ENTRY_VIEW_BASIC", "MANAGED_MEMORY_ENTRY_VIEW_FULL")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMemoriesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listMemoriesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-memories PARENT ACTOR_ID"
	cmd.Short = `*Beta* List memory entries.`
	cmd.Long = `This command is in Beta and may change without notice.

List memory entries.

  Lists memory entries for one actor. An exact path returns the actor's
  entries at that path, ignoring session metadata. Otherwise, path_prefix
  restricts the actor partition. Where the deprecated session_id is ignored,
  each returned entry is the newest for its actor and path. view controls
  whether each returned entry includes memory content.

  Arguments:
    PARENT: Memory store whose entries are listed, in the form
      memory-stores/{managed_memory_store_id}.
    ACTOR_ID: Customer-provided identifier for the actor whose entries are listed.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		listMemoriesReq.Parent = &args[0]
		listMemoriesReq.ActorId = &args[1]

		if listMemoriesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMemoriesLimit)
		}
		if listMemoriesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMemoriesLimit)
		}
		items := c.ListMemoriesIter(sdkgo.WithPaginationUserAgent(ctx), listMemoriesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMemoriesModularOverrides {
		fn(cmd, &listMemoriesReq)
	}

	return cmd
}

// start list-memory-store-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMemoryStorePermissionsOverrides []func(
	*cobra.Command,
	*agentkit.ListMemoryStorePermissionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMemoryStorePermissionsModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ListMemoryStorePermissionsRequest,
)

func newListMemoryStorePermissions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newListMemoryStorePermissionsLegacy, newListMemoryStorePermissionsModular)
}

func newListMemoryStorePermissionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listMemoryStorePermissionsReq agentkit.ListMemoryStorePermissionsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listMemoryStorePermissionsLimit int

	cmd.Flags().IntVar(&listMemoryStorePermissionsReq.PageSize, "page-size", listMemoryStorePermissionsReq.PageSize, `Maximum number of permissions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMemoryStorePermissionsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listMemoryStorePermissionsReq.PageToken, "page-token", listMemoryStorePermissionsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-memory-store-permissions PARENT"
	cmd.Short = `*Beta* List memory store permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

List memory store permissions.

  Lists explicit memory store grants. Only the owner or a workspace admin may
  list permissions.

  Arguments:
    PARENT: Resource name of the store, in the form
      memory-stores/{managed_memory_store_id}.`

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

		listMemoryStorePermissionsReq.Parent = args[0]

		response := w.AgentKit.ListMemoryStorePermissions(ctx, listMemoryStorePermissionsReq)
		if listMemoryStorePermissionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMemoryStorePermissionsLimit)
		}
		if listMemoryStorePermissionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMemoryStorePermissionsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMemoryStorePermissionsOverrides {
		fn(cmd, &listMemoryStorePermissionsReq)
	}

	return cmd
}

func newListMemoryStorePermissionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listMemoryStorePermissionsReq agentkitv1.ListMemoryStorePermissionsRequest
	var listMemoryStorePermissionsLimit int
	flags.PtrVar(cmd.Flags(), &listMemoryStorePermissionsReq.PageSize, "page-size", `Maximum number of permissions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMemoryStorePermissionsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listMemoryStorePermissionsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-memory-store-permissions PARENT"
	cmd.Short = `*Beta* List memory store permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

List memory store permissions.

  Lists explicit memory store grants. Only the owner or a workspace admin may
  list permissions.

  Arguments:
    PARENT: Resource name of the store, in the form
      memory-stores/{managed_memory_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		listMemoryStorePermissionsReq.Parent = &args[0]

		if listMemoryStorePermissionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMemoryStorePermissionsLimit)
		}
		if listMemoryStorePermissionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMemoryStorePermissionsLimit)
		}
		items := c.ListMemoryStorePermissionsIter(sdkgo.WithPaginationUserAgent(ctx), listMemoryStorePermissionsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMemoryStorePermissionsModularOverrides {
		fn(cmd, &listMemoryStorePermissionsReq)
	}

	return cmd
}

// start list-memory-stores command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMemoryStoresOverrides []func(
	*cobra.Command,
	*agentkit.ListManagedMemoryStoresRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMemoryStoresModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ListManagedMemoryStoresRequest,
)

func newListMemoryStores(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newListMemoryStoresLegacy, newListMemoryStoresModular)
}

func newListMemoryStoresLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listMemoryStoresReq agentkit.ListManagedMemoryStoresRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listMemoryStoresLimit int

	cmd.Flags().IntVar(&listMemoryStoresReq.PageSize, "page-size", listMemoryStoresReq.PageSize, `Maximum number of stores to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMemoryStoresLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listMemoryStoresReq.PageToken, "page-token", listMemoryStoresReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-memory-stores"
	cmd.Short = `*Beta* List memory stores.`
	cmd.Long = `This command is in Beta and may change without notice.

List memory stores.

  Lists memory stores in the caller's workspace.`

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

		response := w.AgentKit.ListMemoryStores(ctx, listMemoryStoresReq)
		if listMemoryStoresLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMemoryStoresLimit)
		}
		if listMemoryStoresLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMemoryStoresLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMemoryStoresOverrides {
		fn(cmd, &listMemoryStoresReq)
	}

	return cmd
}

func newListMemoryStoresModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listMemoryStoresReq agentkitv1.ListManagedMemoryStoresRequest
	var listMemoryStoresLimit int
	flags.PtrVar(cmd.Flags(), &listMemoryStoresReq.PageSize, "page-size", `Maximum number of stores to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMemoryStoresLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listMemoryStoresReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-memory-stores"
	cmd.Short = `*Beta* List memory stores.`
	cmd.Long = `This command is in Beta and may change without notice.

List memory stores.

  Lists memory stores in the caller's workspace.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}

		if listMemoryStoresLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMemoryStoresLimit)
		}
		if listMemoryStoresLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMemoryStoresLimit)
		}
		items := c.ListMemoryStoresIter(sdkgo.WithPaginationUserAgent(ctx), listMemoryStoresReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMemoryStoresModularOverrides {
		fn(cmd, &listMemoryStoresReq)
	}

	return cmd
}

// start list-session-items command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionItemsOverrides []func(
	*cobra.Command,
	*agentkit.ListSessionItemsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionItemsModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ListSessionItemsRequest,
)

func newListSessionItems(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newListSessionItemsLegacy, newListSessionItemsModular)
}

func newListSessionItemsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionItemsReq agentkit.ListSessionItemsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSessionItemsLimit int

	cmd.Flags().StringVar(&listSessionItemsReq.OrderBy, "order-by", listSessionItemsReq.OrderBy, `Sort order.`)
	cmd.Flags().IntVar(&listSessionItemsReq.PageSize, "page-size", listSessionItemsReq.PageSize, `Maximum number of items to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionItemsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSessionItemsReq.PageToken, "page-token", listSessionItemsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-session-items PARENT"
	cmd.Short = `*Beta* List session items.`
	cmd.Long = `This command is in Beta and may change without notice.

List session items.

  Lists items in a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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

		listSessionItemsReq.Parent = args[0]

		response := w.AgentKit.ListSessionItems(ctx, listSessionItemsReq)
		if listSessionItemsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionItemsLimit)
		}
		if listSessionItemsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionItemsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionItemsOverrides {
		fn(cmd, &listSessionItemsReq)
	}

	return cmd
}

func newListSessionItemsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionItemsReq agentkitv1.ListSessionItemsRequest
	var listSessionItemsLimit int
	flags.PtrVar(cmd.Flags(), &listSessionItemsReq.OrderBy, "order-by", `Sort order.`)
	flags.PtrVar(cmd.Flags(), &listSessionItemsReq.PageSize, "page-size", `Maximum number of items to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionItemsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSessionItemsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-session-items PARENT"
	cmd.Short = `*Beta* List session items.`
	cmd.Long = `This command is in Beta and may change without notice.

List session items.

  Lists items in a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		listSessionItemsReq.Parent = &args[0]

		if listSessionItemsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionItemsLimit)
		}
		if listSessionItemsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionItemsLimit)
		}
		items := c.ListSessionItemsIter(sdkgo.WithPaginationUserAgent(ctx), listSessionItemsReq)
		return sdkgo.RenderSeq(ctx, items, sdkgo.RawFields{"data": nil})
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionItemsModularOverrides {
		fn(cmd, &listSessionItemsReq)
	}

	return cmd
}

// start list-session-store-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionStorePermissionsOverrides []func(
	*cobra.Command,
	*agentkit.ListSessionStorePermissionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionStorePermissionsModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ListSessionStorePermissionsRequest,
)

func newListSessionStorePermissions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newListSessionStorePermissionsLegacy, newListSessionStorePermissionsModular)
}

func newListSessionStorePermissionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionStorePermissionsReq agentkit.ListSessionStorePermissionsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSessionStorePermissionsLimit int

	cmd.Flags().IntVar(&listSessionStorePermissionsReq.PageSize, "page-size", listSessionStorePermissionsReq.PageSize, `Maximum number of permissions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionStorePermissionsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSessionStorePermissionsReq.PageToken, "page-token", listSessionStorePermissionsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-session-store-permissions PARENT"
	cmd.Short = `*Beta* List session store permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

List session store permissions.

  Lists explicit session store grants. Only the owner or a workspace admin may
  list permissions.

  Arguments:
    PARENT: Resource name of the store, in the form
      session-stores/{session_store_id}.`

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

		listSessionStorePermissionsReq.Parent = args[0]

		response := w.AgentKit.ListSessionStorePermissions(ctx, listSessionStorePermissionsReq)
		if listSessionStorePermissionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionStorePermissionsLimit)
		}
		if listSessionStorePermissionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionStorePermissionsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionStorePermissionsOverrides {
		fn(cmd, &listSessionStorePermissionsReq)
	}

	return cmd
}

func newListSessionStorePermissionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionStorePermissionsReq agentkitv1.ListSessionStorePermissionsRequest
	var listSessionStorePermissionsLimit int
	flags.PtrVar(cmd.Flags(), &listSessionStorePermissionsReq.PageSize, "page-size", `Maximum number of permissions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionStorePermissionsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSessionStorePermissionsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-session-store-permissions PARENT"
	cmd.Short = `*Beta* List session store permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

List session store permissions.

  Lists explicit session store grants. Only the owner or a workspace admin may
  list permissions.

  Arguments:
    PARENT: Resource name of the store, in the form
      session-stores/{session_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		listSessionStorePermissionsReq.Parent = &args[0]

		if listSessionStorePermissionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionStorePermissionsLimit)
		}
		if listSessionStorePermissionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionStorePermissionsLimit)
		}
		items := c.ListSessionStorePermissionsIter(sdkgo.WithPaginationUserAgent(ctx), listSessionStorePermissionsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionStorePermissionsModularOverrides {
		fn(cmd, &listSessionStorePermissionsReq)
	}

	return cmd
}

// start list-session-stores command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionStoresOverrides []func(
	*cobra.Command,
	*agentkit.ListSessionStoresRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionStoresModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ListSessionStoresRequest,
)

func newListSessionStores(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newListSessionStoresLegacy, newListSessionStoresModular)
}

func newListSessionStoresLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionStoresReq agentkit.ListSessionStoresRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSessionStoresLimit int

	cmd.Flags().IntVar(&listSessionStoresReq.PageSize, "page-size", listSessionStoresReq.PageSize, `Maximum number of session stores to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionStoresLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSessionStoresReq.PageToken, "page-token", listSessionStoresReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-session-stores"
	cmd.Short = `*Beta* List session stores.`
	cmd.Long = `This command is in Beta and may change without notice.

List session stores.

  Lists session stores.`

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

		response := w.AgentKit.ListSessionStores(ctx, listSessionStoresReq)
		if listSessionStoresLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionStoresLimit)
		}
		if listSessionStoresLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionStoresLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionStoresOverrides {
		fn(cmd, &listSessionStoresReq)
	}

	return cmd
}

func newListSessionStoresModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionStoresReq agentkitv1.ListSessionStoresRequest
	var listSessionStoresLimit int
	flags.PtrVar(cmd.Flags(), &listSessionStoresReq.PageSize, "page-size", `Maximum number of session stores to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionStoresLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSessionStoresReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-session-stores"
	cmd.Short = `*Beta* List session stores.`
	cmd.Long = `This command is in Beta and may change without notice.

List session stores.

  Lists session stores.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}

		if listSessionStoresLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionStoresLimit)
		}
		if listSessionStoresLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionStoresLimit)
		}
		items := c.ListSessionStoresIter(sdkgo.WithPaginationUserAgent(ctx), listSessionStoresReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionStoresModularOverrides {
		fn(cmd, &listSessionStoresReq)
	}

	return cmd
}

// start list-sessions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionsOverrides []func(
	*cobra.Command,
	*agentkit.ListSessionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSessionsModularOverrides []func(
	*cobra.Command,
	*agentkitv1.ListSessionsRequest,
)

func newListSessions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newListSessionsLegacy, newListSessionsModular)
}

func newListSessionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionsReq agentkit.ListSessionsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSessionsLimit int

	cmd.Flags().StringVar(&listSessionsReq.Filter, "filter", listSessionsReq.Filter, `Filter expression.`)
	cmd.Flags().StringVar(&listSessionsReq.OrderBy, "order-by", listSessionsReq.OrderBy, `Sort order.`)
	cmd.Flags().IntVar(&listSessionsReq.PageSize, "page-size", listSessionsReq.PageSize, `Maximum number of sessions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSessionsReq.PageToken, "page-token", listSessionsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-sessions PARENT"
	cmd.Short = `*Beta* List sessions.`
	cmd.Long = `This command is in Beta and may change without notice.

List sessions.

  Lists sessions within a session store.

  Arguments:
    PARENT: Resource name of the containing session store, in the form
      session-stores/{session_store_id}.`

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

		listSessionsReq.Parent = args[0]

		response := w.AgentKit.ListSessions(ctx, listSessionsReq)
		if listSessionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionsLimit)
		}
		if listSessionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionsOverrides {
		fn(cmd, &listSessionsReq)
	}

	return cmd
}

func newListSessionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSessionsReq agentkitv1.ListSessionsRequest
	var listSessionsLimit int
	flags.PtrVar(cmd.Flags(), &listSessionsReq.Filter, "filter", `Filter expression.`)
	flags.PtrVar(cmd.Flags(), &listSessionsReq.OrderBy, "order-by", `Sort order.`)
	flags.PtrVar(cmd.Flags(), &listSessionsReq.PageSize, "page-size", `Maximum number of sessions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSessionsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSessionsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-sessions PARENT"
	cmd.Short = `*Beta* List sessions.`
	cmd.Long = `This command is in Beta and may change without notice.

List sessions.

  Lists sessions within a session store.

  Arguments:
    PARENT: Resource name of the containing session store, in the form
      session-stores/{session_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		listSessionsReq.Parent = &args[0]

		if listSessionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSessionsLimit)
		}
		if listSessionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSessionsLimit)
		}
		items := c.ListSessionsIter(sdkgo.WithPaginationUserAgent(ctx), listSessionsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSessionsModularOverrides {
		fn(cmd, &listSessionsReq)
	}

	return cmd
}

// start pop-session-item command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var popSessionItemOverrides []func(
	*cobra.Command,
	*agentkit.PopSessionItemRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var popSessionItemModularOverrides []func(
	*cobra.Command,
	*agentkitv1.PopSessionItemRequest,
)

func newPopSessionItem(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newPopSessionItemLegacy, newPopSessionItemModular)
}

func newPopSessionItemLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var popSessionItemReq agentkit.PopSessionItemRequest

	cmd.Use = "pop-session-item PARENT"
	cmd.Short = `*Beta* Pop an item from a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Pop an item from a session.

  Pops the newest item from a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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

		popSessionItemReq.Parent = args[0]

		response, err := w.AgentKit.PopSessionItem(ctx, popSessionItemReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range popSessionItemOverrides {
		fn(cmd, &popSessionItemReq)
	}

	return cmd
}

func newPopSessionItemModular() *cobra.Command {
	cmd := &cobra.Command{}

	var popSessionItemReq agentkitv1.PopSessionItemRequest

	cmd.Use = "pop-session-item PARENT"
	cmd.Short = `*Beta* Pop an item from a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Pop an item from a session.

  Pops the newest item from a session.

  Arguments:
    PARENT: Resource name of the containing session, in the form
      session-stores/{session_store_id}/sessions/{session_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		popSessionItemReq.Parent = &args[0]

		response, err := c.PopSessionItem(ctx, popSessionItemReq)
		if err != nil {
			return err
		}
		return sdkgo.Render(ctx, response, sdkgo.RawFields{"item": {"data": nil}})
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range popSessionItemModularOverrides {
		fn(cmd, &popSessionItemReq)
	}

	return cmd
}

// start revoke-memory-store-permission command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revokeMemoryStorePermissionOverrides []func(
	*cobra.Command,
	*agentkit.RevokeMemoryStorePermissionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revokeMemoryStorePermissionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.RevokeMemoryStorePermissionRequest,
)

func newRevokeMemoryStorePermission(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newRevokeMemoryStorePermissionLegacy, newRevokeMemoryStorePermissionModular)
}

func newRevokeMemoryStorePermissionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var revokeMemoryStorePermissionReq agentkit.RevokeMemoryStorePermissionRequest
	var revokeMemoryStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&revokeMemoryStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "revoke-memory-store-permission NAME"
	cmd.Short = `*Beta* Revoke memory store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Revoke memory store permission.

  Removes a principal's explicit READ and WRITE grants on a memory store. Only
  the owner or a workspace admin may revoke permissions. Ownership and inherited
  access are unaffected.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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
			diags := revokeMemoryStorePermissionJson.Unmarshal(&revokeMemoryStorePermissionReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		revokeMemoryStorePermissionReq.Name = args[0]

		response, err := w.AgentKit.RevokeMemoryStorePermission(ctx, revokeMemoryStorePermissionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revokeMemoryStorePermissionOverrides {
		fn(cmd, &revokeMemoryStorePermissionReq)
	}

	return cmd
}

func newRevokeMemoryStorePermissionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var revokeMemoryStorePermissionReq agentkitv1.RevokeMemoryStorePermissionRequest
	var revokeMemoryStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&revokeMemoryStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "revoke-memory-store-permission NAME"
	cmd.Short = `*Beta* Revoke memory store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Revoke memory store permission.

  Removes a principal's explicit READ and WRITE grants on a memory store. Only
  the owner or a workspace admin may revoke permissions. Ownership and inherited
  access are unaffected.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&revokeMemoryStorePermissionJson, &revokeMemoryStorePermissionReq, &climodMapping, "agentkit/v1.RevokeMemoryStorePermissionRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		revokeMemoryStorePermissionReq.Name = &args[0]

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if revokeMemoryStorePermissionReq.Principal == nil {
			revokeMemoryStorePermissionReq.Principal = new(agentkitv1.StorePrincipal)
		}

		response, err := c.RevokeMemoryStorePermission(ctx, revokeMemoryStorePermissionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revokeMemoryStorePermissionModularOverrides {
		fn(cmd, &revokeMemoryStorePermissionReq)
	}

	return cmd
}

// start revoke-session-store-permission command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revokeSessionStorePermissionOverrides []func(
	*cobra.Command,
	*agentkit.RevokeSessionStorePermissionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revokeSessionStorePermissionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.RevokeSessionStorePermissionRequest,
)

func newRevokeSessionStorePermission(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newRevokeSessionStorePermissionLegacy, newRevokeSessionStorePermissionModular)
}

func newRevokeSessionStorePermissionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var revokeSessionStorePermissionReq agentkit.RevokeSessionStorePermissionRequest
	var revokeSessionStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&revokeSessionStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "revoke-session-store-permission NAME"
	cmd.Short = `*Beta* Revoke session store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Revoke session store permission.

  Removes a principal's explicit READ and WRITE grants on a session store. Only
  the owner or a workspace admin may revoke permissions. Ownership and inherited
  access are unaffected.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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
			diags := revokeSessionStorePermissionJson.Unmarshal(&revokeSessionStorePermissionReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		revokeSessionStorePermissionReq.Name = args[0]

		response, err := w.AgentKit.RevokeSessionStorePermission(ctx, revokeSessionStorePermissionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revokeSessionStorePermissionOverrides {
		fn(cmd, &revokeSessionStorePermissionReq)
	}

	return cmd
}

func newRevokeSessionStorePermissionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var revokeSessionStorePermissionReq agentkitv1.RevokeSessionStorePermissionRequest
	var revokeSessionStorePermissionJson flags.JsonFlag

	cmd.Flags().Var(&revokeSessionStorePermissionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "revoke-session-store-permission NAME"
	cmd.Short = `*Beta* Revoke session store permission.`
	cmd.Long = `This command is in Beta and may change without notice.

Revoke session store permission.

  Removes a principal's explicit READ and WRITE grants on a session store. Only
  the owner or a workspace admin may revoke permissions. Ownership and inherited
  access are unaffected.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&revokeSessionStorePermissionJson, &revokeSessionStorePermissionReq, &climodMapping, "agentkit/v1.RevokeSessionStorePermissionRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		revokeSessionStorePermissionReq.Name = &args[0]

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if revokeSessionStorePermissionReq.Principal == nil {
			revokeSessionStorePermissionReq.Principal = new(agentkitv1.StorePrincipal)
		}

		response, err := c.RevokeSessionStorePermission(ctx, revokeSessionStorePermissionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revokeSessionStorePermissionModularOverrides {
		fn(cmd, &revokeSessionStorePermissionReq)
	}

	return cmd
}

// start search-memories command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchMemoriesOverrides []func(
	*cobra.Command,
	*agentkit.SearchManagedMemoryEntriesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchMemoriesModularOverrides []func(
	*cobra.Command,
	*agentkitv1.SearchManagedMemoryEntriesRequest,
)

func newSearchMemories(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-kit", newSearchMemoriesLegacy, newSearchMemoriesModular)
}

func newSearchMemoriesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var searchMemoriesReq agentkit.SearchManagedMemoryEntriesRequest
	var searchMemoriesJson flags.JsonFlag
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var searchMemoriesLimit int

	cmd.Flags().Var(&searchMemoriesJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().IntVar(&searchMemoriesReq.PageSize, "page-size", searchMemoriesReq.PageSize, `Maximum number of relevance-ranked entries to return.`)
	cmd.Flags().StringVar(&searchMemoriesReq.PathPrefix, "path-prefix", searchMemoriesReq.PathPrefix, `Optional absolute, case-sensitive path prefix used to restrict searched entries within the actor partition.`)
	cmd.Flags().StringVar(&searchMemoriesReq.SessionId, "session-id", searchMemoriesReq.SessionId, `Deprecated: ignored where the service ignores session_id.`)
	cmd.Flags().Var(&searchMemoriesReq.View, "view", `Controls whether each returned entry includes memory content. Supported values: [MANAGED_MEMORY_ENTRY_VIEW_BASIC, MANAGED_MEMORY_ENTRY_VIEW_FULL]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchMemoriesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&searchMemoriesReq.PageToken, "page-token", searchMemoriesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-memories PARENT ACTOR_ID QUERY"
	cmd.Short = `*Beta* Search memory entries.`
	cmd.Long = `This command is in Beta and may change without notice.

Search memory entries.

  Searches memory entries by text query for one actor. Returns matching entries
  and scores ranked by relevance.

  Arguments:
    PARENT: Memory store whose entries are searched, in the form
      memory-stores/{managed_memory_store_id}.
    ACTOR_ID: Customer-provided identifier for the actor whose entries are searched.
    QUERY: Free-form search query. Entries are ranked by how well their content and
      description match it.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'actor_id', 'query' in your JSON input")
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
			diags := searchMemoriesJson.Unmarshal(&searchMemoriesReq)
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
		searchMemoriesReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			searchMemoriesReq.ActorId = args[1]
		}
		if !cmd.Flags().Changed("json") {
			searchMemoriesReq.Query = args[2]
		}

		response := w.AgentKit.SearchMemories(ctx, searchMemoriesReq)
		if searchMemoriesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchMemoriesLimit)
		}
		if searchMemoriesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchMemoriesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchMemoriesOverrides {
		fn(cmd, &searchMemoriesReq)
	}

	return cmd
}

func newSearchMemoriesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var searchMemoriesReq agentkitv1.SearchManagedMemoryEntriesRequest
	var searchMemoriesJson flags.JsonFlag
	var searchMemoriesLimit int

	cmd.Flags().Var(&searchMemoriesJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &searchMemoriesReq.PageSize, "page-size", `Maximum number of relevance-ranked entries to return.`)
	flags.PtrVar(cmd.Flags(), &searchMemoriesReq.PathPrefix, "path-prefix", `Optional absolute, case-sensitive path prefix used to restrict searched entries within the actor partition.`)
	flags.PtrVar(cmd.Flags(), &searchMemoriesReq.SessionId, "session-id", `Deprecated: ignored where the service ignores session_id.`)
	flags.EnumVar(cmd.Flags(), &searchMemoriesReq.View, "view", "ManagedMemoryEntryView", `Controls whether each returned entry includes memory content. Supported values: [MANAGED_MEMORY_ENTRY_VIEW_BASIC, MANAGED_MEMORY_ENTRY_VIEW_FULL]`, "MANAGED_MEMORY_ENTRY_VIEW_BASIC", "MANAGED_MEMORY_ENTRY_VIEW_FULL")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchMemoriesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &searchMemoriesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-memories PARENT ACTOR_ID QUERY"
	cmd.Short = `*Beta* Search memory entries.`
	cmd.Long = `This command is in Beta and may change without notice.

Search memory entries.

  Searches memory entries by text query for one actor. Returns matching entries
  and scores ranked by relevance.

  Arguments:
    PARENT: Memory store whose entries are searched, in the form
      memory-stores/{managed_memory_store_id}.
    ACTOR_ID: Customer-provided identifier for the actor whose entries are searched.
    QUERY: Free-form search query. Entries are ranked by how well their content and
      description match it.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'actor_id', 'query' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, agentkitv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&searchMemoriesJson, &searchMemoriesReq, &climodMapping, "agentkit/v1.SearchManagedMemoryEntriesRequest")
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
		searchMemoriesReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			searchMemoriesReq.ActorId = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			searchMemoriesReq.Query = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if searchMemoriesReq.ActorId == nil {
			searchMemoriesReq.ActorId = new(string)
		}
		if searchMemoriesReq.Query == nil {
			searchMemoriesReq.Query = new(string)
		}

		if searchMemoriesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchMemoriesLimit)
		}
		if searchMemoriesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchMemoriesLimit)
		}
		items := c.SearchMemoriesIter(sdkgo.WithPaginationUserAgent(ctx), searchMemoriesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchMemoriesModularOverrides {
		fn(cmd, &searchMemoriesReq)
	}

	return cmd
}

// start update-memory command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMemoryOverrides []func(
	*cobra.Command,
	*agentkit.UpdateManagedMemoryEntryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMemoryModularOverrides []func(
	*cobra.Command,
	*agentkitv1.UpdateManagedMemoryEntryRequest,
)

func newUpdateMemory() *cobra.Command {
	cmd := &cobra.Command{}

	var updateMemoryReq agentkit.UpdateManagedMemoryEntryRequest
	updateMemoryReq.ManagedMemoryEntry = agentkit.ManagedMemoryEntry{}
	var updateMemoryJson flags.JsonFlag

	cmd.Flags().Var(&updateMemoryJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateMemoryReq.ManagedMemoryEntry.Content, "content", updateMemoryReq.ManagedMemoryEntry.Content, `Optional free-form memory content.`)
	cmd.Flags().StringVar(&updateMemoryReq.ManagedMemoryEntry.Description, "description", updateMemoryReq.ManagedMemoryEntry.Description, `Human-readable description of the memory entry.`)
	cmd.Flags().StringVar(&updateMemoryReq.ManagedMemoryEntry.Name, "name", updateMemoryReq.ManagedMemoryEntry.Name, `Resource name in the form memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.`)
	cmd.Flags().StringVar(&updateMemoryReq.ManagedMemoryEntry.SessionId, "session-id", updateMemoryReq.ManagedMemoryEntry.SessionId, `Deprecated: memory entries are identified by (actor_id, path).`)
	cmd.Flags().Var(&updateMemoryReq.ManagedMemoryEntry.SourceType, "source-type", `Which writer created this entry. Supported values: [MANAGED_MEMORY_ENTRY_SOURCE_TYPE_AGENT, MANAGED_MEMORY_ENTRY_SOURCE_TYPE_DREAMER]`)

	cmd.Use = "update-memory NAME UPDATE_MASK ACTOR_ID PATH"
	cmd.Short = `*Beta* Update a memory entry.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a memory entry.

  Updates selected mutable fields on a memory entry. Identity fields are
  immutable.

  Arguments:
    NAME: Resource name in the form
      memory-stores/{managed_memory_store_id}/entries/{managed_memory_entry_id}.
      Required for updates; assigned by the service on creation.
    UPDATE_MASK: Fields to update. Only content and description may be updated.
    ACTOR_ID: Customer-provided identifier for the actor whose memory this entry
      represents.
    PATH: Absolute, case-sensitive path identifying the entry within its actor and,
      where the deprecated session_id is not ignored, its optional session.
      Paths must begin with / and must not contain empty, . or ..
      segments.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'actor_id', 'path' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateMemoryJson.Unmarshal(&updateMemoryReq.ManagedMemoryEntry)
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
		updateMemoryReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateMemoryReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateMemoryReq.ManagedMemoryEntry.ActorId = args[2]
		}
		if !cmd.Flags().Changed("json") {
			updateMemoryReq.ManagedMemoryEntry.Path = args[3]
		}

		response, err := w.AgentKit.UpdateMemory(ctx, updateMemoryReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateMemoryOverrides {
		fn(cmd, &updateMemoryReq)
	}

	return cmd
}

// start update-memory-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMemoryStoreOverrides []func(
	*cobra.Command,
	*agentkit.UpdateManagedMemoryStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMemoryStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.UpdateManagedMemoryStoreRequest,
)

func newUpdateMemoryStore() *cobra.Command {
	cmd := &cobra.Command{}

	var updateMemoryStoreReq agentkit.UpdateManagedMemoryStoreRequest
	updateMemoryStoreReq.ManagedMemoryStore = agentkit.ManagedMemoryStore{}
	var updateMemoryStoreJson flags.JsonFlag

	cmd.Flags().Var(&updateMemoryStoreJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateMemoryStoreReq.ManagedMemoryStore.Description, "description", updateMemoryStoreReq.ManagedMemoryStore.Description, `Human-readable description of the memory store.`)
	cmd.Flags().StringVar(&updateMemoryStoreReq.ManagedMemoryStore.DisplayName, "display-name", updateMemoryStoreReq.ManagedMemoryStore.DisplayName, `Deprecated compatibility alias for the caller-provided memory store ID.`)
	// TODO: complex arg: storage_backend

	cmd.Use = "update-memory-store NAME UPDATE_MASK"
	cmd.Short = `*Beta* Update a memory store.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a memory store.

  Updates a memory store's description and metadata.

  Arguments:
    NAME: Resource name in the form memory-stores/{managed_memory_store_id}.
    UPDATE_MASK: Only description and metadata may be updated. Selecting description
      while leaving it unset clears it. Selecting metadata replaces the entire
      map.`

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
			diags := updateMemoryStoreJson.Unmarshal(&updateMemoryStoreReq.ManagedMemoryStore)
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
		updateMemoryStoreReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateMemoryStoreReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		response, err := w.AgentKit.UpdateMemoryStore(ctx, updateMemoryStoreReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateMemoryStoreOverrides {
		fn(cmd, &updateMemoryStoreReq)
	}

	return cmd
}

// start update-session command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSessionOverrides []func(
	*cobra.Command,
	*agentkit.UpdateSessionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSessionModularOverrides []func(
	*cobra.Command,
	*agentkitv1.UpdateSessionRequest,
)

func newUpdateSession() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSessionReq agentkit.UpdateSessionRequest
	updateSessionReq.Session = agentkit.Session{}
	var updateSessionJson flags.JsonFlag

	cmd.Flags().Var(&updateSessionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: map via StringToStringVar: metadata
	cmd.Flags().StringVar(&updateSessionReq.Session.ParentSessionId, "parent-session-id", updateSessionReq.Session.ParentSessionId, `Immediate parent session ID.`)

	cmd.Use = "update-session NAME UPDATE_MASK ACTOR_ID"
	cmd.Short = `*Beta* Update a session.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a session.

  Updates a session's mutable fields.

  Arguments:
    NAME: Resource name in the form
      session-stores/{session_store_id}/sessions/{session_id}.
    UPDATE_MASK: Fields to update. Only metadata is mutable; any other path returns
      INVALID_PARAMETER_VALUE. The supplied metadata map replaces the
      session's labels; an empty map clears them.
    ACTOR_ID: Opaque caller-provided identifier for the application actor associated
      with the session.

      This is application data and has no Databricks authentication or
      authorization semantics. Use the same value as the Managed Memory Entry
      actor_id when storing memories associated with this actor. Every session
      must set it. A child session must use the same value as its parent.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'actor_id' in your JSON input")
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
			diags := updateSessionJson.Unmarshal(&updateSessionReq.Session)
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
		updateSessionReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateSessionReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateSessionReq.Session.ActorId = args[2]
		}

		response, err := w.AgentKit.UpdateSession(ctx, updateSessionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSessionOverrides {
		fn(cmd, &updateSessionReq)
	}

	return cmd
}

// start update-session-store command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSessionStoreOverrides []func(
	*cobra.Command,
	*agentkit.UpdateSessionStoreRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSessionStoreModularOverrides []func(
	*cobra.Command,
	*agentkitv1.UpdateSessionStoreRequest,
)

func newUpdateSessionStore() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSessionStoreReq agentkit.UpdateSessionStoreRequest
	updateSessionStoreReq.SessionStore = agentkit.SessionStore{}
	var updateSessionStoreJson flags.JsonFlag

	cmd.Flags().Var(&updateSessionStoreJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateSessionStoreReq.SessionStore.Description, "description", updateSessionStoreReq.SessionStore.Description, `Human-readable description of the session store.`)
	// TODO: map via StringToStringVar: metadata

	cmd.Use = "update-session-store NAME UPDATE_MASK"
	cmd.Short = `*Beta* Update a session store.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a session store.

  Updates a session store's description and metadata.

  Arguments:
    NAME: Resource name in the form session-stores/{session_store_id}.
    UPDATE_MASK: Fields to update. Only description and metadata are mutable; any other
      path returns INVALID_PARAMETER_VALUE.`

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
			diags := updateSessionStoreJson.Unmarshal(&updateSessionStoreReq.SessionStore)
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
		updateSessionStoreReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateSessionStoreReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		response, err := w.AgentKit.UpdateSessionStore(ctx, updateSessionStoreReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSessionStoreOverrides {
		fn(cmd, &updateSessionStoreReq)
	}

	return cmd
}

// end service AgentKit
