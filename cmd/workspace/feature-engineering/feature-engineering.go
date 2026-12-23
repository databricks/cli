// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package feature_engineering

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/experimental/api"
	"github.com/databricks/databricks-sdk-go/service/ml"
	types "github.com/databricks/sdk-go/core/types"
	features "github.com/databricks/sdk-go/features/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "feature-engineering",
	Short:   `Feature Engineering provides APIs for managing features and materialized features.`,
	GroupID: "ml",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Feature Engineering provides APIs for managing features and materialized
  features.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newBackfillFeatures(ctx))
	cmd.AddCommand(newCancelOperation())
	cmd.AddCommand(newCreateFeature(ctx))
	cmd.AddCommand(newCreateFeatureSpec(ctx))
	cmd.AddCommand(newCreateKafkaConfig(ctx))
	cmd.AddCommand(newCreateMaterializationSet(ctx))
	cmd.AddCommand(newCreateMaterializedFeature(ctx))
	cmd.AddCommand(newCreateStream(ctx))
	cmd.AddCommand(newDeleteFeature(ctx))
	cmd.AddCommand(newDeleteFeatureSpec(ctx))
	cmd.AddCommand(newDeleteKafkaConfig(ctx))
	cmd.AddCommand(newDeleteMaterializationSet(ctx))
	cmd.AddCommand(newDeleteMaterializedFeature(ctx))
	cmd.AddCommand(newDeleteStream(ctx))
	cmd.AddCommand(newGetFeature(ctx))
	cmd.AddCommand(newGetFeatureSpec(ctx))
	cmd.AddCommand(newGetKafkaConfig(ctx))
	cmd.AddCommand(newGetMaterializationSet(ctx))
	cmd.AddCommand(newGetMaterializedFeature(ctx))
	cmd.AddCommand(newGetOperation(ctx))
	cmd.AddCommand(newGetStream(ctx))
	cmd.AddCommand(newListFeatures(ctx))
	cmd.AddCommand(newListKafkaConfigs(ctx))
	cmd.AddCommand(newListMaterializedFeatures(ctx))
	cmd.AddCommand(newListStreams(ctx))
	cmd.AddCommand(newPurgeFeatureEntities(ctx))
	cmd.AddCommand(newTriggerMaterializationSet(ctx))
	cmd.AddCommand(newUpdateFeature())
	cmd.AddCommand(newUpdateKafkaConfig())
	cmd.AddCommand(newUpdateMaterializationSet())
	cmd.AddCommand(newUpdateMaterializedFeature())
	cmd.AddCommand(newUpdateStream())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start backfill-features command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var backfillFeaturesOverrides []func(
	*cobra.Command,
	*ml.BackfillFeaturesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var backfillFeaturesModularOverrides []func(
	*cobra.Command,
	*features.BackfillFeaturesRequest,
)

func newBackfillFeatures(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newBackfillFeaturesLegacy, newBackfillFeaturesModular)
}

func newBackfillFeaturesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var backfillFeaturesReq ml.BackfillFeaturesRequest
	var backfillFeaturesJson flags.JsonFlag

	var backfillFeaturesSkipWait bool
	var backfillFeaturesTimeout time.Duration

	cmd.Flags().BoolVar(&backfillFeaturesSkipWait, "no-wait", backfillFeaturesSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&backfillFeaturesTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&backfillFeaturesJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&backfillFeaturesReq.BudgetPolicyId, "budget-policy-id", backfillFeaturesReq.BudgetPolicyId, `The budget policy ID, in UUID format, used to attribute the serverless compute cost of this backfill.`)
	cmd.Flags().StringVar(&backfillFeaturesReq.RequestId, "request-id", backfillFeaturesReq.RequestId, `Idempotency token for the request.`)
	// TODO: map via StringToStringVar: tags

	cmd.Use = "backfill-features"
	cmd.Short = `Backfill features.`
	cmd.Long = `Backfill features.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := backfillFeaturesJson.Unmarshal(&backfillFeaturesReq)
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

		// Determine which mode to execute based on flags.
		switch {
		case backfillFeaturesSkipWait:
			wait, err := w.FeatureEngineering.BackfillFeatures(ctx, backfillFeaturesReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.FeatureEngineering.GetOperation(ctx, ml.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.FeatureEngineering.BackfillFeatures(ctx, backfillFeaturesReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for backfill-features to complete...")

			// Wait for completion.
			opts := api.WithTimeout(backfillFeaturesTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range backfillFeaturesOverrides {
		fn(cmd, &backfillFeaturesReq)
	}

	return cmd
}

func newBackfillFeaturesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var backfillFeaturesReq features.BackfillFeaturesRequest
	var backfillFeaturesJson flags.JsonFlag

	var backfillFeaturesSkipWait bool
	var backfillFeaturesTimeout time.Duration

	cmd.Flags().BoolVar(&backfillFeaturesSkipWait, "no-wait", backfillFeaturesSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&backfillFeaturesTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&backfillFeaturesJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &backfillFeaturesReq.BudgetPolicyId, "budget-policy-id", `The budget policy ID, in UUID format, used to attribute the serverless compute cost of this backfill.`)
	flags.PtrVar(cmd.Flags(), &backfillFeaturesReq.RequestId, "request-id", `Idempotency token for the request.`)

	cmd.Use = "backfill-features"
	cmd.Short = `Backfill features.`
	cmd.Long = `Backfill features.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&backfillFeaturesJson, &backfillFeaturesReq, &climodMapping, "features/v1.BackfillFeaturesRequest")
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

		wait, err := c.BackfillFeatures(ctx, backfillFeaturesReq)
		if err != nil {
			return err
		}
		if backfillFeaturesSkipWait {
			operation, err := c.GetOperation(ctx, features.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "backfill-features", backfillFeaturesTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range backfillFeaturesModularOverrides {
		fn(cmd, &backfillFeaturesReq)
	}

	return cmd
}

// start cancel-operation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelOperationOverrides []func(
	*cobra.Command,
	*ml.CancelOperationRequest,
)

func newCancelOperation() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelOperationReq ml.CancelOperationRequest

	cmd.Use = "cancel-operation NAME"
	cmd.Short = `Cancel an operation.`
	cmd.Long = `Cancel an operation.

  Arguments:
    NAME: The name of the operation resource to be cancelled.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		cancelOperationReq.Name = args[0]

		err = w.FeatureEngineering.CancelOperation(ctx, cancelOperationReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelOperationOverrides {
		fn(cmd, &cancelOperationReq)
	}

	return cmd
}

// start create-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createFeatureOverrides []func(
	*cobra.Command,
	*ml.CreateFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createFeatureModularOverrides []func(
	*cobra.Command,
	*features.CreateFeatureRequest,
)

func newCreateFeature(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newCreateFeatureLegacy, newCreateFeatureModular)
}

func newCreateFeatureLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createFeatureReq ml.CreateFeatureRequest
	createFeatureReq.Feature = ml.Feature{}
	var createFeatureJson flags.JsonFlag

	cmd.Flags().Var(&createFeatureJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createFeatureReq.Feature.Description, "description", createFeatureReq.Feature.Description, `The description of the feature.`)
	// TODO: array: entities
	cmd.Flags().StringVar(&createFeatureReq.Feature.FilterCondition, "filter-condition", createFeatureReq.Feature.FilterCondition, ``)
	// TODO: array: inputs
	// TODO: complex arg: lineage_context
	// TODO: complex arg: time_window
	// TODO: complex arg: timeseries_column

	cmd.Use = "create-feature FULL_NAME SOURCE FUNCTION"
	cmd.Short = `Create a feature.`
	cmd.Long = `Create a feature.

  Create a Feature.

  Arguments:
    FULL_NAME: The full three-part name (catalog, schema, name) of the feature.
    SOURCE: The data source of the feature.
    FUNCTION: The function by which the feature is computed.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'full_name', 'source', 'function' in your JSON input")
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
			diags := createFeatureJson.Unmarshal(&createFeatureReq.Feature)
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
		if !cmd.Flags().Changed("json") {
			createFeatureReq.Feature.FullName = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createFeatureReq.Feature.Source)
			if err != nil {
				return fmt.Errorf("invalid SOURCE: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createFeatureReq.Feature.Function)
			if err != nil {
				return fmt.Errorf("invalid FUNCTION: %s", args[2])
			}

		}

		response, err := w.FeatureEngineering.CreateFeature(ctx, createFeatureReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createFeatureOverrides {
		fn(cmd, &createFeatureReq)
	}

	return cmd
}

func newCreateFeatureModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createFeatureReq features.CreateFeatureRequest
	createFeatureReq.Feature = &features.Feature{}
	var createFeatureJson flags.JsonFlag

	cmd.Flags().Var(&createFeatureJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createFeatureReq.Feature.Description, "description", `The description of the feature.`)
	flags.PtrVar(cmd.Flags(), &createFeatureReq.Feature.FilterCondition, "filter-condition", ``)

	cmd.Use = "create-feature FULL_NAME SOURCE FUNCTION"
	cmd.Short = `Create a feature.`
	cmd.Long = `Create a feature.

  Create a Feature.

  Arguments:
    FULL_NAME: The full three-part name (catalog, schema, name) of the feature.
    SOURCE: The data source of the feature.
    FUNCTION: The function by which the feature is computed.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'full_name', 'source', 'function' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createFeatureJson, createFeatureReq.Feature, &climodMapping, "features/v1.Feature")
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
		if !cmd.Flags().Changed("json") {
			createFeatureReq.Feature.FullName = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid SOURCE: %s", args[1])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid FUNCTION: %s", args[2])
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createFeatureReq.Feature.FullName == nil {
			createFeatureReq.Feature.FullName = new(string)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createFeatureReq.Feature.Function == nil {
			createFeatureReq.Feature.Function = new(features.Function)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createFeatureReq.Feature.Source == nil {
			createFeatureReq.Feature.Source = new(features.DataSource)
		}

		response, err := c.CreateFeature(ctx, createFeatureReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createFeatureModularOverrides {
		fn(cmd, &createFeatureReq)
	}

	return cmd
}

// start create-feature-spec command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createFeatureSpecOverrides []func(
	*cobra.Command,
	*ml.CreateFeatureSpecRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createFeatureSpecModularOverrides []func(
	*cobra.Command,
	*features.CreateFeatureSpecRequest,
)

func newCreateFeatureSpec(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newCreateFeatureSpecLegacy, newCreateFeatureSpecModular)
}

func newCreateFeatureSpecLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createFeatureSpecReq ml.CreateFeatureSpecRequest
	createFeatureSpecReq.FeatureSpec = ml.FeatureSpec{}
	var createFeatureSpecJson flags.JsonFlag

	cmd.Flags().Var(&createFeatureSpecJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: exclude_columns
	// TODO: complex arg: extra_pip_requirements
	// TODO: array: features

	cmd.Use = "create-feature-spec NAME"
	cmd.Short = `Create a feature spec.`
	cmd.Long = `Create a feature spec.

  Arguments:
    NAME: Three-part name (catalog.schema.feature_spec) of the feature spec.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createFeatureSpecJson.Unmarshal(&createFeatureSpecReq.FeatureSpec)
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
		if !cmd.Flags().Changed("json") {
			createFeatureSpecReq.FeatureSpec.Name = args[0]
		}

		response, err := w.FeatureEngineering.CreateFeatureSpec(ctx, createFeatureSpecReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createFeatureSpecOverrides {
		fn(cmd, &createFeatureSpecReq)
	}

	return cmd
}

func newCreateFeatureSpecModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createFeatureSpecReq features.CreateFeatureSpecRequest
	createFeatureSpecReq.FeatureSpec = &features.FeatureSpec{}
	var createFeatureSpecJson flags.JsonFlag

	cmd.Flags().Var(&createFeatureSpecJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-feature-spec NAME"
	cmd.Short = `Create a feature spec.`
	cmd.Long = `Create a feature spec.

  Arguments:
    NAME: Three-part name (catalog.schema.feature_spec) of the feature spec.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createFeatureSpecJson, createFeatureSpecReq.FeatureSpec, &climodMapping, "features/v1.FeatureSpec")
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
		if !cmd.Flags().Changed("json") {
			createFeatureSpecReq.FeatureSpec.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createFeatureSpecReq.FeatureSpec.Name == nil {
			createFeatureSpecReq.FeatureSpec.Name = new(string)
		}

		response, err := c.CreateFeatureSpec(ctx, createFeatureSpecReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createFeatureSpecModularOverrides {
		fn(cmd, &createFeatureSpecReq)
	}

	return cmd
}

// start create-kafka-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createKafkaConfigOverrides []func(
	*cobra.Command,
	*ml.CreateKafkaConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createKafkaConfigModularOverrides []func(
	*cobra.Command,
	*features.CreateKafkaConfigRequest,
)

func newCreateKafkaConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newCreateKafkaConfigLegacy, newCreateKafkaConfigModular)
}

func newCreateKafkaConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createKafkaConfigReq ml.CreateKafkaConfigRequest
	createKafkaConfigReq.KafkaConfig = ml.KafkaConfig{}
	var createKafkaConfigJson flags.JsonFlag

	cmd.Flags().Var(&createKafkaConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: backfill_source
	// TODO: map via StringToStringVar: extra_options
	// TODO: complex arg: ingestion_config
	// TODO: complex arg: key_schema
	// TODO: complex arg: value_schema

	cmd.Use = "create-kafka-config NAME BOOTSTRAP_SERVERS SUBSCRIPTION_MODE AUTH_CONFIG"
	cmd.Short = `Create a Kafka config.`
	cmd.Long = `Create a Kafka config.

  Create a Kafka config. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.

  Arguments:
    NAME: Name that uniquely identifies this Kafka config within the metastore. This
      will be the identifier used from the Feature object to reference these
      configs for a feature. Can be distinct from topic name.
    BOOTSTRAP_SERVERS: A comma-separated list of host/port pairs pointing to Kafka cluster.
    SUBSCRIPTION_MODE: Options to configure which Kafka topics to pull data from.
    AUTH_CONFIG: Authentication configuration for connection to topics.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'bootstrap_servers', 'subscription_mode', 'auth_config' in your JSON input")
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
			diags := createKafkaConfigJson.Unmarshal(&createKafkaConfigReq.KafkaConfig)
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
		if !cmd.Flags().Changed("json") {
			createKafkaConfigReq.KafkaConfig.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createKafkaConfigReq.KafkaConfig.BootstrapServers = args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createKafkaConfigReq.KafkaConfig.SubscriptionMode)
			if err != nil {
				return fmt.Errorf("invalid SUBSCRIPTION_MODE: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createKafkaConfigReq.KafkaConfig.AuthConfig)
			if err != nil {
				return fmt.Errorf("invalid AUTH_CONFIG: %s", args[3])
			}

		}

		response, err := w.FeatureEngineering.CreateKafkaConfig(ctx, createKafkaConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createKafkaConfigOverrides {
		fn(cmd, &createKafkaConfigReq)
	}

	return cmd
}

func newCreateKafkaConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createKafkaConfigReq features.CreateKafkaConfigRequest
	createKafkaConfigReq.KafkaConfig = &features.KafkaConfig{}
	var createKafkaConfigJson flags.JsonFlag

	cmd.Flags().Var(&createKafkaConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-kafka-config NAME BOOTSTRAP_SERVERS SUBSCRIPTION_MODE AUTH_CONFIG"
	cmd.Short = `Create a Kafka config.`
	cmd.Long = `Create a Kafka config.

  Create a Kafka config. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.

  Arguments:
    NAME: Name that uniquely identifies this Kafka config within the metastore. This
      will be the identifier used from the Feature object to reference these
      configs for a feature. Can be distinct from topic name.
    BOOTSTRAP_SERVERS: A comma-separated list of host/port pairs pointing to Kafka cluster.
    SUBSCRIPTION_MODE: Options to configure which Kafka topics to pull data from.
    AUTH_CONFIG: Authentication configuration for connection to topics.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'bootstrap_servers', 'subscription_mode', 'auth_config' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createKafkaConfigJson, createKafkaConfigReq.KafkaConfig, &climodMapping, "features/v1.KafkaConfig")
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
		if !cmd.Flags().Changed("json") {
			createKafkaConfigReq.KafkaConfig.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createKafkaConfigReq.KafkaConfig.BootstrapServers = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid SUBSCRIPTION_MODE: %s", args[2])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid AUTH_CONFIG: %s", args[3])
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if createKafkaConfigReq.KafkaConfig.AuthConfig == nil {
			createKafkaConfigReq.KafkaConfig.AuthConfig = new(features.AuthConfig)
		}
		if createKafkaConfigReq.KafkaConfig.BootstrapServers == nil {
			createKafkaConfigReq.KafkaConfig.BootstrapServers = new(string)
		}
		if createKafkaConfigReq.KafkaConfig.Name == nil {
			createKafkaConfigReq.KafkaConfig.Name = new(string)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createKafkaConfigReq.KafkaConfig.SubscriptionMode == nil {
			createKafkaConfigReq.KafkaConfig.SubscriptionMode = new(features.SubscriptionMode)
		}

		response, err := c.CreateKafkaConfig(ctx, createKafkaConfigReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createKafkaConfigModularOverrides {
		fn(cmd, &createKafkaConfigReq)
	}

	return cmd
}

// start create-materialization-set command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMaterializationSetOverrides []func(
	*cobra.Command,
	*ml.CreateMaterializationSetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMaterializationSetModularOverrides []func(
	*cobra.Command,
	*features.CreateMaterializationSetRequest,
)

func newCreateMaterializationSet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newCreateMaterializationSetLegacy, newCreateMaterializationSetModular)
}

func newCreateMaterializationSetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createMaterializationSetReq ml.CreateMaterializationSetRequest
	createMaterializationSetReq.MaterializationSet = ml.MaterializationSet{}
	var createMaterializationSetJson flags.JsonFlag

	var createMaterializationSetSkipWait bool
	var createMaterializationSetTimeout time.Duration

	cmd.Flags().BoolVar(&createMaterializationSetSkipWait, "no-wait", createMaterializationSetSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createMaterializationSetTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createMaterializationSetJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createMaterializationSetReq.RequestId, "request-id", createMaterializationSetReq.RequestId, `Idempotency token for the request.`)
	cmd.Flags().StringVar(&createMaterializationSetReq.MaterializationSet.MaterializationSetId, "materialization-set-id", createMaterializationSetReq.MaterializationSet.MaterializationSetId, `Server-assigned unique identifier for the materialization set.`)
	// TODO: array: materialized_features

	cmd.Use = "create-materialization-set"
	cmd.Short = `Create a materialization set.`
	cmd.Long = `Create a materialization set.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createMaterializationSetJson.Unmarshal(&createMaterializationSetReq.MaterializationSet)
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

		// Determine which mode to execute based on flags.
		switch {
		case createMaterializationSetSkipWait:
			wait, err := w.FeatureEngineering.CreateMaterializationSet(ctx, createMaterializationSetReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.FeatureEngineering.GetOperation(ctx, ml.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.FeatureEngineering.CreateMaterializationSet(ctx, createMaterializationSetReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-materialization-set to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createMaterializationSetTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMaterializationSetOverrides {
		fn(cmd, &createMaterializationSetReq)
	}

	return cmd
}

func newCreateMaterializationSetModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createMaterializationSetReq features.CreateMaterializationSetRequest
	createMaterializationSetReq.MaterializationSet = &features.MaterializationSet{}
	var createMaterializationSetJson flags.JsonFlag

	var createMaterializationSetSkipWait bool
	var createMaterializationSetTimeout time.Duration

	cmd.Flags().BoolVar(&createMaterializationSetSkipWait, "no-wait", createMaterializationSetSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createMaterializationSetTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createMaterializationSetJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createMaterializationSetReq.RequestId, "request-id", `Idempotency token for the request.`)
	flags.PtrVar(cmd.Flags(), &createMaterializationSetReq.MaterializationSet.MaterializationSetId, "materialization-set-id", `Server-assigned unique identifier for the materialization set.`)

	cmd.Use = "create-materialization-set"
	cmd.Short = `Create a materialization set.`
	cmd.Long = `Create a materialization set.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createMaterializationSetJson, createMaterializationSetReq.MaterializationSet, &climodMapping, "features/v1.MaterializationSet")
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

		wait, err := c.CreateMaterializationSet(ctx, createMaterializationSetReq)
		if err != nil {
			return err
		}
		if createMaterializationSetSkipWait {
			operation, err := c.GetOperation(ctx, features.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-materialization-set", createMaterializationSetTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMaterializationSetModularOverrides {
		fn(cmd, &createMaterializationSetReq)
	}

	return cmd
}

// start create-materialized-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMaterializedFeatureOverrides []func(
	*cobra.Command,
	*ml.CreateMaterializedFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMaterializedFeatureModularOverrides []func(
	*cobra.Command,
	*features.CreateMaterializedFeatureRequest,
)

func newCreateMaterializedFeature(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newCreateMaterializedFeatureLegacy, newCreateMaterializedFeatureModular)
}

func newCreateMaterializedFeatureLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createMaterializedFeatureReq ml.CreateMaterializedFeatureRequest
	createMaterializedFeatureReq.MaterializedFeature = ml.MaterializedFeature{}
	var createMaterializedFeatureJson flags.JsonFlag

	cmd.Flags().Var(&createMaterializedFeatureJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createMaterializedFeatureReq.MaterializedFeature.BudgetPolicyId, "budget-policy-id", createMaterializedFeatureReq.MaterializedFeature.BudgetPolicyId, `The ID of the budget policy used to attribute the serverless compute cost of this materialization.`)
	cmd.Flags().StringVar(&createMaterializedFeatureReq.MaterializedFeature.CronSchedule, "cron-schedule", createMaterializedFeatureReq.MaterializedFeature.CronSchedule, ``)
	// TODO: complex arg: cron_schedule_trigger
	// TODO: complex arg: external_trigger
	cmd.Flags().StringVar(&createMaterializedFeatureReq.MaterializedFeature.MaterializedFeatureId, "materialized-feature-id", createMaterializedFeatureReq.MaterializedFeature.MaterializedFeatureId, `Server-assigned unique identifier for the materialized feature.`)
	// TODO: complex arg: notifications
	// TODO: complex arg: offline_store_config
	// TODO: complex arg: online_store_config
	// TODO: complex arg: operations
	cmd.Flags().Var(&createMaterializedFeatureReq.MaterializedFeature.PipelineScheduleState, "pipeline-schedule-state", `Deprecated: This legacy pipeline setting does not control batch job scheduling. Supported values: [ACTIVE, PAUSED, SNAPSHOT]`)
	// TODO: complex arg: streaming_mode
	// TODO: complex arg: table_trigger
	// TODO: map via StringToStringVar: tags

	cmd.Use = "create-materialized-feature FEATURE_NAME"
	cmd.Short = `Create a materialized feature.`
	cmd.Long = `Create a materialized feature.

  Arguments:
    FEATURE_NAME: The full name of the feature in Unity Catalog.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'feature_name' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createMaterializedFeatureJson.Unmarshal(&createMaterializedFeatureReq.MaterializedFeature)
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
		if !cmd.Flags().Changed("json") {
			createMaterializedFeatureReq.MaterializedFeature.FeatureName = args[0]
		}

		response, err := w.FeatureEngineering.CreateMaterializedFeature(ctx, createMaterializedFeatureReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMaterializedFeatureOverrides {
		fn(cmd, &createMaterializedFeatureReq)
	}

	return cmd
}

func newCreateMaterializedFeatureModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createMaterializedFeatureReq features.CreateMaterializedFeatureRequest
	createMaterializedFeatureReq.MaterializedFeature = &features.MaterializedFeature{}
	var createMaterializedFeatureJson flags.JsonFlag

	cmd.Flags().Var(&createMaterializedFeatureJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createMaterializedFeatureReq.MaterializedFeature.BudgetPolicyId, "budget-policy-id", `The ID of the budget policy used to attribute the serverless compute cost of this materialization.`)
	flags.PtrVar(cmd.Flags(), &createMaterializedFeatureReq.MaterializedFeature.CronSchedule, "cron-schedule", ``)
	flags.PtrVar(cmd.Flags(), &createMaterializedFeatureReq.MaterializedFeature.MaterializedFeatureId, "materialized-feature-id", `Server-assigned unique identifier for the materialized feature.`)
	flags.EnumVar(cmd.Flags(), &createMaterializedFeatureReq.MaterializedFeature.PipelineScheduleState, "pipeline-schedule-state", "MaterializedFeaturePipelineScheduleState", `Deprecated: This legacy pipeline setting does not control batch job scheduling. Supported values: [ACTIVE, PAUSED, SNAPSHOT]`, "ACTIVE", "PAUSED", "SNAPSHOT")

	cmd.Use = "create-materialized-feature FEATURE_NAME"
	cmd.Short = `Create a materialized feature.`
	cmd.Long = `Create a materialized feature.

  Arguments:
    FEATURE_NAME: The full name of the feature in Unity Catalog.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'feature_name' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createMaterializedFeatureJson, createMaterializedFeatureReq.MaterializedFeature, &climodMapping, "features/v1.MaterializedFeature")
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
		if !cmd.Flags().Changed("json") {
			createMaterializedFeatureReq.MaterializedFeature.FeatureName = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createMaterializedFeatureReq.MaterializedFeature.FeatureName == nil {
			createMaterializedFeatureReq.MaterializedFeature.FeatureName = new(string)
		}

		response, err := c.CreateMaterializedFeature(ctx, createMaterializedFeatureReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMaterializedFeatureModularOverrides {
		fn(cmd, &createMaterializedFeatureReq)
	}

	return cmd
}

// start create-stream command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createStreamOverrides []func(
	*cobra.Command,
	*ml.CreateStreamRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createStreamModularOverrides []func(
	*cobra.Command,
	*features.CreateStreamRequest,
)

func newCreateStream(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newCreateStreamLegacy, newCreateStreamModular)
}

func newCreateStreamLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createStreamReq ml.CreateStreamRequest
	createStreamReq.Stream = ml.Stream{}
	var createStreamJson flags.JsonFlag

	cmd.Flags().Var(&createStreamJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createStreamReq.Stream.Description, "description", createStreamReq.Stream.Description, `User-provided description.`)
	// TODO: array: excluded_columns
	cmd.Flags().StringVar(&createStreamReq.Stream.RecordTypeFilter, "record-type-filter", createStreamReq.Stream.RecordTypeFilter, `Optional SQL predicate to filter which record types from a streaming channel (e.g.`)

	cmd.Use = "create-stream NAME SOURCE_CONFIG CONNECTION_CONFIG SCHEMA_CONFIG INGESTION_CONFIG"
	cmd.Short = `Create a Stream.`
	cmd.Long = `Create a Stream.

  Create a Stream, a governed UC entity representing an external streaming data
  source.

  Arguments:
    NAME: Full three-part (catalog.schema.stream) name of the stream.
    SOURCE_CONFIG: Source-specific configuration. Determines the streaming platform source.
    CONNECTION_CONFIG: Specifies how to connect and authenticate to the stream platform.
    SCHEMA_CONFIG: Schema definitions for the stream, provided either directly on the Stream
      or resolved from an external schema registry through a UC Connection.
    INGESTION_CONFIG: Configuration for streaming data ingestion: the managed table storing an
      offline copy of forward fill data and optional historical backfill.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'source_config', 'connection_config', 'schema_config', 'ingestion_config' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createStreamJson.Unmarshal(&createStreamReq.Stream)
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
		if !cmd.Flags().Changed("json") {
			createStreamReq.Stream.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createStreamReq.Stream.SourceConfig)
			if err != nil {
				return fmt.Errorf("invalid SOURCE_CONFIG: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createStreamReq.Stream.ConnectionConfig)
			if err != nil {
				return fmt.Errorf("invalid CONNECTION_CONFIG: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createStreamReq.Stream.SchemaConfig)
			if err != nil {
				return fmt.Errorf("invalid SCHEMA_CONFIG: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[4], &createStreamReq.Stream.IngestionConfig)
			if err != nil {
				return fmt.Errorf("invalid INGESTION_CONFIG: %s", args[4])
			}

		}

		response, err := w.FeatureEngineering.CreateStream(ctx, createStreamReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createStreamOverrides {
		fn(cmd, &createStreamReq)
	}

	return cmd
}

func newCreateStreamModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createStreamReq features.CreateStreamRequest
	createStreamReq.Stream = &features.Stream{}
	var createStreamJson flags.JsonFlag

	cmd.Flags().Var(&createStreamJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createStreamReq.Stream.Description, "description", `User-provided description.`)
	flags.PtrVar(cmd.Flags(), &createStreamReq.Stream.RecordTypeFilter, "record-type-filter", `Optional SQL predicate to filter which record types from a streaming channel (e.g.`)

	cmd.Use = "create-stream NAME SOURCE_CONFIG CONNECTION_CONFIG SCHEMA_CONFIG INGESTION_CONFIG"
	cmd.Short = `Create a Stream.`
	cmd.Long = `Create a Stream.

  Create a Stream, a governed UC entity representing an external streaming data
  source.

  Arguments:
    NAME: Full three-part (catalog.schema.stream) name of the stream.
    SOURCE_CONFIG: Source-specific configuration. Determines the streaming platform source.
    CONNECTION_CONFIG: Specifies how to connect and authenticate to the stream platform.
    SCHEMA_CONFIG: Schema definitions for the stream, provided either directly on the Stream
      or resolved from an external schema registry through a UC Connection.
    INGESTION_CONFIG: Configuration for streaming data ingestion: the managed table storing an
      offline copy of forward fill data and optional historical backfill.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'source_config', 'connection_config', 'schema_config', 'ingestion_config' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createStreamJson, createStreamReq.Stream, &climodMapping, "features/v1.Stream")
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
		if !cmd.Flags().Changed("json") {
			createStreamReq.Stream.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid SOURCE_CONFIG: %s", args[1])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid CONNECTION_CONFIG: %s", args[2])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid SCHEMA_CONFIG: %s", args[3])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid INGESTION_CONFIG: %s", args[4])
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if createStreamReq.Stream.ConnectionConfig == nil {
			createStreamReq.Stream.ConnectionConfig = new(features.StreamConnectionConfig)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createStreamReq.Stream.IngestionConfig == nil {
			createStreamReq.Stream.IngestionConfig = new(features.IngestionConfig)
		}
		if createStreamReq.Stream.Name == nil {
			createStreamReq.Stream.Name = new(string)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createStreamReq.Stream.SchemaConfig == nil {
			createStreamReq.Stream.SchemaConfig = new(features.StreamSchemaConfig)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createStreamReq.Stream.SourceConfig == nil {
			createStreamReq.Stream.SourceConfig = new(features.StreamSourceConfig)
		}

		response, err := c.CreateStream(ctx, createStreamReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createStreamModularOverrides {
		fn(cmd, &createStreamReq)
	}

	return cmd
}

// start delete-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteFeatureOverrides []func(
	*cobra.Command,
	*ml.DeleteFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteFeatureModularOverrides []func(
	*cobra.Command,
	*features.DeleteFeatureRequest,
)

func newDeleteFeature(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newDeleteFeatureLegacy, newDeleteFeatureModular)
}

func newDeleteFeatureLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteFeatureReq ml.DeleteFeatureRequest

	cmd.Use = "delete-feature FULL_NAME"
	cmd.Short = `Delete a feature.`
	cmd.Long = `Delete a feature.

  Delete a Feature.

  Arguments:
    FULL_NAME: Name of the feature to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteFeatureReq.FullName = args[0]

		err = w.FeatureEngineering.DeleteFeature(ctx, deleteFeatureReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteFeatureOverrides {
		fn(cmd, &deleteFeatureReq)
	}

	return cmd
}

func newDeleteFeatureModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteFeatureReq features.DeleteFeatureRequest

	cmd.Use = "delete-feature FULL_NAME"
	cmd.Short = `Delete a feature.`
	cmd.Long = `Delete a feature.

  Delete a Feature.

  Arguments:
    FULL_NAME: Name of the feature to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		deleteFeatureReq.FullName = &args[0]

		err = c.DeleteFeature(ctx, deleteFeatureReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteFeatureModularOverrides {
		fn(cmd, &deleteFeatureReq)
	}

	return cmd
}

// start delete-feature-spec command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteFeatureSpecOverrides []func(
	*cobra.Command,
	*ml.DeleteFeatureSpecRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteFeatureSpecModularOverrides []func(
	*cobra.Command,
	*features.DeleteFeatureSpecRequest,
)

func newDeleteFeatureSpec(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newDeleteFeatureSpecLegacy, newDeleteFeatureSpecModular)
}

func newDeleteFeatureSpecLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteFeatureSpecReq ml.DeleteFeatureSpecRequest

	cmd.Use = "delete-feature-spec NAME"
	cmd.Short = `Delete a feature spec.`
	cmd.Long = `Delete a feature spec.

  Arguments:
    NAME: Three-part name (catalog.schema.feature_spec) of the feature spec to
      delete.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteFeatureSpecReq.Name = args[0]

		err = w.FeatureEngineering.DeleteFeatureSpec(ctx, deleteFeatureSpecReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteFeatureSpecOverrides {
		fn(cmd, &deleteFeatureSpecReq)
	}

	return cmd
}

func newDeleteFeatureSpecModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteFeatureSpecReq features.DeleteFeatureSpecRequest

	cmd.Use = "delete-feature-spec NAME"
	cmd.Short = `Delete a feature spec.`
	cmd.Long = `Delete a feature spec.

  Arguments:
    NAME: Three-part name (catalog.schema.feature_spec) of the feature spec to
      delete.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		deleteFeatureSpecReq.Name = &args[0]

		err = c.DeleteFeatureSpec(ctx, deleteFeatureSpecReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteFeatureSpecModularOverrides {
		fn(cmd, &deleteFeatureSpecReq)
	}

	return cmd
}

// start delete-kafka-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteKafkaConfigOverrides []func(
	*cobra.Command,
	*ml.DeleteKafkaConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteKafkaConfigModularOverrides []func(
	*cobra.Command,
	*features.DeleteKafkaConfigRequest,
)

func newDeleteKafkaConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newDeleteKafkaConfigLegacy, newDeleteKafkaConfigModular)
}

func newDeleteKafkaConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteKafkaConfigReq ml.DeleteKafkaConfigRequest

	cmd.Use = "delete-kafka-config NAME"
	cmd.Short = `Delete a Kafka config.`
	cmd.Long = `Delete a Kafka config.

  Delete a Kafka config. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.

  Arguments:
    NAME: Name of the Kafka config to delete.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteKafkaConfigReq.Name = args[0]

		err = w.FeatureEngineering.DeleteKafkaConfig(ctx, deleteKafkaConfigReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteKafkaConfigOverrides {
		fn(cmd, &deleteKafkaConfigReq)
	}

	return cmd
}

func newDeleteKafkaConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteKafkaConfigReq features.DeleteKafkaConfigRequest

	cmd.Use = "delete-kafka-config NAME"
	cmd.Short = `Delete a Kafka config.`
	cmd.Long = `Delete a Kafka config.

  Delete a Kafka config. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.

  Arguments:
    NAME: Name of the Kafka config to delete.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		deleteKafkaConfigReq.Name = &args[0]

		err = c.DeleteKafkaConfig(ctx, deleteKafkaConfigReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteKafkaConfigModularOverrides {
		fn(cmd, &deleteKafkaConfigReq)
	}

	return cmd
}

// start delete-materialization-set command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMaterializationSetOverrides []func(
	*cobra.Command,
	*ml.DeleteMaterializationSetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMaterializationSetModularOverrides []func(
	*cobra.Command,
	*features.DeleteMaterializationSetRequest,
)

func newDeleteMaterializationSet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newDeleteMaterializationSetLegacy, newDeleteMaterializationSetModular)
}

func newDeleteMaterializationSetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMaterializationSetReq ml.DeleteMaterializationSetRequest

	var deleteMaterializationSetSkipWait bool
	var deleteMaterializationSetTimeout time.Duration

	cmd.Flags().BoolVar(&deleteMaterializationSetSkipWait, "no-wait", deleteMaterializationSetSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteMaterializationSetTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().BoolVar(&deleteMaterializationSetReq.AllowMissing, "allow-missing", deleteMaterializationSetReq.AllowMissing, `Return success instead of NOT_FOUND when the set does not exist, so a repeated destroy is idempotent.`)
	cmd.Flags().StringVar(&deleteMaterializationSetReq.RequestId, "request-id", deleteMaterializationSetReq.RequestId, `Idempotency token for the request.`)

	cmd.Use = "delete-materialization-set MATERIALIZATION_SET_ID"
	cmd.Short = `Delete a materialization set.`
	cmd.Long = `Delete a materialization set.

  Delete a materialization set and every materialized feature in it. The set is
  gone afterwards, so a later read returns NOT_FOUND and the set id is free to
  use again.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    MATERIALIZATION_SET_ID: The ID of the materialization set to delete.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteMaterializationSetReq.MaterializationSetId = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteMaterializationSetSkipWait:
			wait, err := w.FeatureEngineering.DeleteMaterializationSet(ctx, deleteMaterializationSetReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.FeatureEngineering.GetOperation(ctx, ml.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.FeatureEngineering.DeleteMaterializationSet(ctx, deleteMaterializationSetReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-materialization-set to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteMaterializationSetTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMaterializationSetOverrides {
		fn(cmd, &deleteMaterializationSetReq)
	}

	return cmd
}

func newDeleteMaterializationSetModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMaterializationSetReq features.DeleteMaterializationSetRequest

	var deleteMaterializationSetSkipWait bool
	var deleteMaterializationSetTimeout time.Duration

	cmd.Flags().BoolVar(&deleteMaterializationSetSkipWait, "no-wait", deleteMaterializationSetSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteMaterializationSetTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)
	flags.PtrVar(cmd.Flags(), &deleteMaterializationSetReq.AllowMissing, "allow-missing", `Return success instead of NOT_FOUND when the set does not exist, so a repeated destroy is idempotent.`)
	flags.PtrVar(cmd.Flags(), &deleteMaterializationSetReq.RequestId, "request-id", `Idempotency token for the request.`)

	cmd.Use = "delete-materialization-set MATERIALIZATION_SET_ID"
	cmd.Short = `Delete a materialization set.`
	cmd.Long = `Delete a materialization set.

  Delete a materialization set and every materialized feature in it. The set is
  gone afterwards, so a later read returns NOT_FOUND and the set id is free to
  use again.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    MATERIALIZATION_SET_ID: The ID of the materialization set to delete.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		deleteMaterializationSetReq.MaterializationSetId = &args[0]

		wait, err := c.DeleteMaterializationSet(ctx, deleteMaterializationSetReq)
		if err != nil {
			return err
		}
		if deleteMaterializationSetSkipWait {
			operation, err := c.GetOperation(ctx, features.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-materialization-set", deleteMaterializationSetTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMaterializationSetModularOverrides {
		fn(cmd, &deleteMaterializationSetReq)
	}

	return cmd
}

// start delete-materialized-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMaterializedFeatureOverrides []func(
	*cobra.Command,
	*ml.DeleteMaterializedFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMaterializedFeatureModularOverrides []func(
	*cobra.Command,
	*features.DeleteMaterializedFeatureRequest,
)

func newDeleteMaterializedFeature(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newDeleteMaterializedFeatureLegacy, newDeleteMaterializedFeatureModular)
}

func newDeleteMaterializedFeatureLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMaterializedFeatureReq ml.DeleteMaterializedFeatureRequest

	cmd.Use = "delete-materialized-feature MATERIALIZED_FEATURE_ID"
	cmd.Short = `Delete a materialized feature.`
	cmd.Long = `Delete a materialized feature.

  Arguments:
    MATERIALIZED_FEATURE_ID: The ID of the materialized feature to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteMaterializedFeatureReq.MaterializedFeatureId = args[0]

		err = w.FeatureEngineering.DeleteMaterializedFeature(ctx, deleteMaterializedFeatureReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMaterializedFeatureOverrides {
		fn(cmd, &deleteMaterializedFeatureReq)
	}

	return cmd
}

func newDeleteMaterializedFeatureModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMaterializedFeatureReq features.DeleteMaterializedFeatureRequest

	cmd.Use = "delete-materialized-feature MATERIALIZED_FEATURE_ID"
	cmd.Short = `Delete a materialized feature.`
	cmd.Long = `Delete a materialized feature.

  Arguments:
    MATERIALIZED_FEATURE_ID: The ID of the materialized feature to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		deleteMaterializedFeatureReq.MaterializedFeatureId = &args[0]

		err = c.DeleteMaterializedFeature(ctx, deleteMaterializedFeatureReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMaterializedFeatureModularOverrides {
		fn(cmd, &deleteMaterializedFeatureReq)
	}

	return cmd
}

// start delete-stream command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteStreamOverrides []func(
	*cobra.Command,
	*ml.DeleteStreamRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteStreamModularOverrides []func(
	*cobra.Command,
	*features.DeleteStreamRequest,
)

func newDeleteStream(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newDeleteStreamLegacy, newDeleteStreamModular)
}

func newDeleteStreamLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteStreamReq ml.DeleteStreamRequest

	cmd.Use = "delete-stream NAME"
	cmd.Short = `Delete a Stream.`
	cmd.Long = `Delete a Stream.

  Delete a Stream by its full three-part name (catalog.schema.stream).

  Arguments:
    NAME: Full three-part name (catalog.schema.stream) of the Stream to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteStreamReq.Name = args[0]

		err = w.FeatureEngineering.DeleteStream(ctx, deleteStreamReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteStreamOverrides {
		fn(cmd, &deleteStreamReq)
	}

	return cmd
}

func newDeleteStreamModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteStreamReq features.DeleteStreamRequest

	cmd.Use = "delete-stream NAME"
	cmd.Short = `Delete a Stream.`
	cmd.Long = `Delete a Stream.

  Delete a Stream by its full three-part name (catalog.schema.stream).

  Arguments:
    NAME: Full three-part name (catalog.schema.stream) of the Stream to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		deleteStreamReq.Name = &args[0]

		err = c.DeleteStream(ctx, deleteStreamReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteStreamModularOverrides {
		fn(cmd, &deleteStreamReq)
	}

	return cmd
}

// start get-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFeatureOverrides []func(
	*cobra.Command,
	*ml.GetFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFeatureModularOverrides []func(
	*cobra.Command,
	*features.GetFeatureRequest,
)

func newGetFeature(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newGetFeatureLegacy, newGetFeatureModular)
}

func newGetFeatureLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getFeatureReq ml.GetFeatureRequest

	cmd.Use = "get-feature FULL_NAME"
	cmd.Short = `Get a feature.`
	cmd.Long = `Get a feature.

  Get a Feature.

  Arguments:
    FULL_NAME: Name of the feature to get.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getFeatureReq.FullName = args[0]

		response, err := w.FeatureEngineering.GetFeature(ctx, getFeatureReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFeatureOverrides {
		fn(cmd, &getFeatureReq)
	}

	return cmd
}

func newGetFeatureModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getFeatureReq features.GetFeatureRequest

	cmd.Use = "get-feature FULL_NAME"
	cmd.Short = `Get a feature.`
	cmd.Long = `Get a feature.

  Get a Feature.

  Arguments:
    FULL_NAME: Name of the feature to get.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		getFeatureReq.FullName = &args[0]

		response, err := c.GetFeature(ctx, getFeatureReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFeatureModularOverrides {
		fn(cmd, &getFeatureReq)
	}

	return cmd
}

// start get-feature-spec command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFeatureSpecOverrides []func(
	*cobra.Command,
	*ml.GetFeatureSpecRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFeatureSpecModularOverrides []func(
	*cobra.Command,
	*features.GetFeatureSpecRequest,
)

func newGetFeatureSpec(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newGetFeatureSpecLegacy, newGetFeatureSpecModular)
}

func newGetFeatureSpecLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getFeatureSpecReq ml.GetFeatureSpecRequest

	cmd.Use = "get-feature-spec NAME"
	cmd.Short = `Get a feature spec.`
	cmd.Long = `Get a feature spec.

  Arguments:
    NAME: Three-part name (catalog.schema.feature_spec) of the feature spec to get.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getFeatureSpecReq.Name = args[0]

		response, err := w.FeatureEngineering.GetFeatureSpec(ctx, getFeatureSpecReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFeatureSpecOverrides {
		fn(cmd, &getFeatureSpecReq)
	}

	return cmd
}

func newGetFeatureSpecModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getFeatureSpecReq features.GetFeatureSpecRequest

	cmd.Use = "get-feature-spec NAME"
	cmd.Short = `Get a feature spec.`
	cmd.Long = `Get a feature spec.

  Arguments:
    NAME: Three-part name (catalog.schema.feature_spec) of the feature spec to get.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		getFeatureSpecReq.Name = &args[0]

		response, err := c.GetFeatureSpec(ctx, getFeatureSpecReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFeatureSpecModularOverrides {
		fn(cmd, &getFeatureSpecReq)
	}

	return cmd
}

// start get-kafka-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getKafkaConfigOverrides []func(
	*cobra.Command,
	*ml.GetKafkaConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getKafkaConfigModularOverrides []func(
	*cobra.Command,
	*features.GetKafkaConfigRequest,
)

func newGetKafkaConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newGetKafkaConfigLegacy, newGetKafkaConfigModular)
}

func newGetKafkaConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getKafkaConfigReq ml.GetKafkaConfigRequest

	cmd.Use = "get-kafka-config NAME"
	cmd.Short = `Get a Kafka config.`
	cmd.Long = `Get a Kafka config.

  Get a Kafka config. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.

  Arguments:
    NAME: Name of the Kafka config to get.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getKafkaConfigReq.Name = args[0]

		response, err := w.FeatureEngineering.GetKafkaConfig(ctx, getKafkaConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getKafkaConfigOverrides {
		fn(cmd, &getKafkaConfigReq)
	}

	return cmd
}

func newGetKafkaConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getKafkaConfigReq features.GetKafkaConfigRequest

	cmd.Use = "get-kafka-config NAME"
	cmd.Short = `Get a Kafka config.`
	cmd.Long = `Get a Kafka config.

  Get a Kafka config. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.

  Arguments:
    NAME: Name of the Kafka config to get.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		getKafkaConfigReq.Name = &args[0]

		response, err := c.GetKafkaConfig(ctx, getKafkaConfigReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getKafkaConfigModularOverrides {
		fn(cmd, &getKafkaConfigReq)
	}

	return cmd
}

// start get-materialization-set command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMaterializationSetOverrides []func(
	*cobra.Command,
	*ml.GetMaterializationSetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMaterializationSetModularOverrides []func(
	*cobra.Command,
	*features.GetMaterializationSetRequest,
)

func newGetMaterializationSet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newGetMaterializationSetLegacy, newGetMaterializationSetModular)
}

func newGetMaterializationSetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMaterializationSetReq ml.GetMaterializationSetRequest

	cmd.Use = "get-materialization-set MATERIALIZATION_SET_ID"
	cmd.Short = `Get a materialization set.`
	cmd.Long = `Get a materialization set.

  Get a materialization set and the materialized features in it. A set whose
  materialized feature members have all been deleted is returned with an empty
  member list.

  Arguments:
    MATERIALIZATION_SET_ID: The ID of the materialization set.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getMaterializationSetReq.MaterializationSetId = args[0]

		response, err := w.FeatureEngineering.GetMaterializationSet(ctx, getMaterializationSetReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMaterializationSetOverrides {
		fn(cmd, &getMaterializationSetReq)
	}

	return cmd
}

func newGetMaterializationSetModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMaterializationSetReq features.GetMaterializationSetRequest

	cmd.Use = "get-materialization-set MATERIALIZATION_SET_ID"
	cmd.Short = `Get a materialization set.`
	cmd.Long = `Get a materialization set.

  Get a materialization set and the materialized features in it. A set whose
  materialized feature members have all been deleted is returned with an empty
  member list.

  Arguments:
    MATERIALIZATION_SET_ID: The ID of the materialization set.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		getMaterializationSetReq.MaterializationSetId = &args[0]

		response, err := c.GetMaterializationSet(ctx, getMaterializationSetReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMaterializationSetModularOverrides {
		fn(cmd, &getMaterializationSetReq)
	}

	return cmd
}

// start get-materialized-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMaterializedFeatureOverrides []func(
	*cobra.Command,
	*ml.GetMaterializedFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMaterializedFeatureModularOverrides []func(
	*cobra.Command,
	*features.GetMaterializedFeatureRequest,
)

func newGetMaterializedFeature(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newGetMaterializedFeatureLegacy, newGetMaterializedFeatureModular)
}

func newGetMaterializedFeatureLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMaterializedFeatureReq ml.GetMaterializedFeatureRequest

	cmd.Use = "get-materialized-feature MATERIALIZED_FEATURE_ID"
	cmd.Short = `Get a materialized feature.`
	cmd.Long = `Get a materialized feature.

  Arguments:
    MATERIALIZED_FEATURE_ID: The ID of the materialized feature.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getMaterializedFeatureReq.MaterializedFeatureId = args[0]

		response, err := w.FeatureEngineering.GetMaterializedFeature(ctx, getMaterializedFeatureReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMaterializedFeatureOverrides {
		fn(cmd, &getMaterializedFeatureReq)
	}

	return cmd
}

func newGetMaterializedFeatureModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMaterializedFeatureReq features.GetMaterializedFeatureRequest

	cmd.Use = "get-materialized-feature MATERIALIZED_FEATURE_ID"
	cmd.Short = `Get a materialized feature.`
	cmd.Long = `Get a materialized feature.

  Arguments:
    MATERIALIZED_FEATURE_ID: The ID of the materialized feature.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		getMaterializedFeatureReq.MaterializedFeatureId = &args[0]

		response, err := c.GetMaterializedFeature(ctx, getMaterializedFeatureReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMaterializedFeatureModularOverrides {
		fn(cmd, &getMaterializedFeatureReq)
	}

	return cmd
}

// start get-operation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOperationOverrides []func(
	*cobra.Command,
	*ml.GetOperationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOperationModularOverrides []func(
	*cobra.Command,
	*features.GetOperationRequest,
)

func newGetOperation(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newGetOperationLegacy, newGetOperationModular)
}

func newGetOperationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getOperationReq ml.GetOperationRequest

	cmd.Use = "get-operation NAME"
	cmd.Short = `Get an operation.`
	cmd.Long = `Get an operation.

  Arguments:
    NAME: The name of the operation resource.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getOperationReq.Name = args[0]

		response, err := w.FeatureEngineering.GetOperation(ctx, getOperationReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getOperationOverrides {
		fn(cmd, &getOperationReq)
	}

	return cmd
}

func newGetOperationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getOperationReq features.GetOperationRequest

	cmd.Use = "get-operation NAME"
	cmd.Short = `Get an operation.`
	cmd.Long = `Get an operation.

  Arguments:
    NAME: The name of the operation resource.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		getOperationReq.Name = &args[0]

		response, err := c.GetOperation(ctx, getOperationReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getOperationModularOverrides {
		fn(cmd, &getOperationReq)
	}

	return cmd
}

// start get-stream command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getStreamOverrides []func(
	*cobra.Command,
	*ml.GetStreamRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getStreamModularOverrides []func(
	*cobra.Command,
	*features.GetStreamRequest,
)

func newGetStream(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newGetStreamLegacy, newGetStreamModular)
}

func newGetStreamLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getStreamReq ml.GetStreamRequest

	cmd.Use = "get-stream NAME"
	cmd.Short = `Get a Stream.`
	cmd.Long = `Get a Stream.

  Get a Stream by its full three-part name (catalog.schema.stream).

  Arguments:
    NAME: Full three-part name (catalog.schema.stream) of the Stream to get.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getStreamReq.Name = args[0]

		response, err := w.FeatureEngineering.GetStream(ctx, getStreamReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getStreamOverrides {
		fn(cmd, &getStreamReq)
	}

	return cmd
}

func newGetStreamModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getStreamReq features.GetStreamRequest

	cmd.Use = "get-stream NAME"
	cmd.Short = `Get a Stream.`
	cmd.Long = `Get a Stream.

  Get a Stream by its full three-part name (catalog.schema.stream).

  Arguments:
    NAME: Full three-part name (catalog.schema.stream) of the Stream to get.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		getStreamReq.Name = &args[0]

		response, err := c.GetStream(ctx, getStreamReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getStreamModularOverrides {
		fn(cmd, &getStreamReq)
	}

	return cmd
}

// start list-features command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listFeaturesOverrides []func(
	*cobra.Command,
	*ml.ListFeaturesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listFeaturesModularOverrides []func(
	*cobra.Command,
	*features.ListFeaturesRequest,
)

func newListFeatures(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newListFeaturesLegacy, newListFeaturesModular)
}

func newListFeaturesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listFeaturesReq ml.ListFeaturesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listFeaturesLimit int

	cmd.Flags().IntVar(&listFeaturesReq.PageSize, "page-size", listFeaturesReq.PageSize, `The maximum number of results to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listFeaturesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listFeaturesReq.PageToken, "page-token", listFeaturesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-features CATALOG_NAME SCHEMA_NAME"
	cmd.Short = `List features.`
	cmd.Long = `List features.

  List Features.

  Arguments:
    CATALOG_NAME: Name of parent catalog for features of interest.
    SCHEMA_NAME: Name of parent schema relative to its parent catalog.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listFeaturesReq.CatalogName = args[0]
		listFeaturesReq.SchemaName = args[1]

		response := w.FeatureEngineering.ListFeatures(ctx, listFeaturesReq)
		if listFeaturesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listFeaturesLimit)
		}
		if listFeaturesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listFeaturesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listFeaturesOverrides {
		fn(cmd, &listFeaturesReq)
	}

	return cmd
}

func newListFeaturesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listFeaturesReq features.ListFeaturesRequest
	var listFeaturesLimit int
	flags.PtrVar(cmd.Flags(), &listFeaturesReq.PageSize, "page-size", `The maximum number of results to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listFeaturesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listFeaturesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-features CATALOG_NAME SCHEMA_NAME"
	cmd.Short = `List features.`
	cmd.Long = `List features.

  List Features.

  Arguments:
    CATALOG_NAME: Name of parent catalog for features of interest.
    SCHEMA_NAME: Name of parent schema relative to its parent catalog.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		listFeaturesReq.CatalogName = &args[0]
		listFeaturesReq.SchemaName = &args[1]

		if listFeaturesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listFeaturesLimit)
		}
		if listFeaturesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listFeaturesLimit)
		}
		items := c.ListFeaturesIter(sdkgo.WithPaginationUserAgent(ctx), listFeaturesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listFeaturesModularOverrides {
		fn(cmd, &listFeaturesReq)
	}

	return cmd
}

// start list-kafka-configs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listKafkaConfigsOverrides []func(
	*cobra.Command,
	*ml.ListKafkaConfigsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listKafkaConfigsModularOverrides []func(
	*cobra.Command,
	*features.ListKafkaConfigsRequest,
)

func newListKafkaConfigs(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newListKafkaConfigsLegacy, newListKafkaConfigsModular)
}

func newListKafkaConfigsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listKafkaConfigsReq ml.ListKafkaConfigsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listKafkaConfigsLimit int

	cmd.Flags().IntVar(&listKafkaConfigsReq.PageSize, "page-size", listKafkaConfigsReq.PageSize, `The maximum number of results to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listKafkaConfigsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listKafkaConfigsReq.PageToken, "page-token", listKafkaConfigsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-kafka-configs"
	cmd.Short = `List Kafka configs.`
	cmd.Long = `List Kafka configs.

  List Kafka configs. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.FeatureEngineering.ListKafkaConfigs(ctx, listKafkaConfigsReq)
		if listKafkaConfigsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listKafkaConfigsLimit)
		}
		if listKafkaConfigsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listKafkaConfigsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listKafkaConfigsOverrides {
		fn(cmd, &listKafkaConfigsReq)
	}

	return cmd
}

func newListKafkaConfigsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listKafkaConfigsReq features.ListKafkaConfigsRequest
	var listKafkaConfigsLimit int
	flags.PtrVar(cmd.Flags(), &listKafkaConfigsReq.PageSize, "page-size", `The maximum number of results to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listKafkaConfigsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listKafkaConfigsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-kafka-configs"
	cmd.Short = `List Kafka configs.`
	cmd.Long = `List Kafka configs.

  List Kafka configs. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}

		if listKafkaConfigsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listKafkaConfigsLimit)
		}
		if listKafkaConfigsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listKafkaConfigsLimit)
		}
		items := c.ListKafkaConfigsIter(sdkgo.WithPaginationUserAgent(ctx), listKafkaConfigsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listKafkaConfigsModularOverrides {
		fn(cmd, &listKafkaConfigsReq)
	}

	return cmd
}

// start list-materialized-features command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMaterializedFeaturesOverrides []func(
	*cobra.Command,
	*ml.ListMaterializedFeaturesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMaterializedFeaturesModularOverrides []func(
	*cobra.Command,
	*features.ListMaterializedFeaturesRequest,
)

func newListMaterializedFeatures(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newListMaterializedFeaturesLegacy, newListMaterializedFeaturesModular)
}

func newListMaterializedFeaturesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listMaterializedFeaturesReq ml.ListMaterializedFeaturesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listMaterializedFeaturesLimit int

	cmd.Flags().StringVar(&listMaterializedFeaturesReq.FeatureName, "feature-name", listMaterializedFeaturesReq.FeatureName, `Filter by feature name.`)
	cmd.Flags().IntVar(&listMaterializedFeaturesReq.PageSize, "page-size", listMaterializedFeaturesReq.PageSize, `The maximum number of results to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMaterializedFeaturesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listMaterializedFeaturesReq.PageToken, "page-token", listMaterializedFeaturesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-materialized-features"
	cmd.Short = `List materialized features.`
	cmd.Long = `List materialized features.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.FeatureEngineering.ListMaterializedFeatures(ctx, listMaterializedFeaturesReq)
		if listMaterializedFeaturesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMaterializedFeaturesLimit)
		}
		if listMaterializedFeaturesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMaterializedFeaturesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMaterializedFeaturesOverrides {
		fn(cmd, &listMaterializedFeaturesReq)
	}

	return cmd
}

func newListMaterializedFeaturesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listMaterializedFeaturesReq features.ListMaterializedFeaturesRequest
	var listMaterializedFeaturesLimit int
	flags.PtrVar(cmd.Flags(), &listMaterializedFeaturesReq.FeatureName, "feature-name", `Filter by feature name.`)
	flags.PtrVar(cmd.Flags(), &listMaterializedFeaturesReq.PageSize, "page-size", `The maximum number of results to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMaterializedFeaturesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listMaterializedFeaturesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-materialized-features"
	cmd.Short = `List materialized features.`
	cmd.Long = `List materialized features.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}

		if listMaterializedFeaturesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMaterializedFeaturesLimit)
		}
		if listMaterializedFeaturesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMaterializedFeaturesLimit)
		}
		items := c.ListMaterializedFeaturesIter(sdkgo.WithPaginationUserAgent(ctx), listMaterializedFeaturesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMaterializedFeaturesModularOverrides {
		fn(cmd, &listMaterializedFeaturesReq)
	}

	return cmd
}

// start list-streams command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listStreamsOverrides []func(
	*cobra.Command,
	*ml.ListStreamsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listStreamsModularOverrides []func(
	*cobra.Command,
	*features.ListStreamsRequest,
)

func newListStreams(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newListStreamsLegacy, newListStreamsModular)
}

func newListStreamsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listStreamsReq ml.ListStreamsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listStreamsLimit int

	cmd.Flags().IntVar(&listStreamsReq.PageSize, "page-size", listStreamsReq.PageSize, `The maximum number of results to return.`)
	cmd.Flags().StringVar(&listStreamsReq.Parent, "parent", listStreamsReq.Parent, `Two-part name (catalog.schema) of the parent under which to list Streams.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listStreamsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listStreamsReq.PageToken, "page-token", listStreamsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-streams"
	cmd.Short = `List Streams.`
	cmd.Long = `List Streams.

  List Streams under a given catalog.schema parent.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.FeatureEngineering.ListStreams(ctx, listStreamsReq)
		if listStreamsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listStreamsLimit)
		}
		if listStreamsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listStreamsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listStreamsOverrides {
		fn(cmd, &listStreamsReq)
	}

	return cmd
}

func newListStreamsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listStreamsReq features.ListStreamsRequest
	var listStreamsLimit int
	flags.PtrVar(cmd.Flags(), &listStreamsReq.PageSize, "page-size", `The maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listStreamsReq.Parent, "parent", `Two-part name (catalog.schema) of the parent under which to list Streams.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listStreamsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listStreamsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-streams"
	cmd.Short = `List Streams.`
	cmd.Long = `List Streams.

  List Streams under a given catalog.schema parent.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}

		if listStreamsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listStreamsLimit)
		}
		if listStreamsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listStreamsLimit)
		}
		items := c.ListStreamsIter(sdkgo.WithPaginationUserAgent(ctx), listStreamsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listStreamsModularOverrides {
		fn(cmd, &listStreamsReq)
	}

	return cmd
}

// start purge-feature-entities command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var purgeFeatureEntitiesOverrides []func(
	*cobra.Command,
	*ml.PurgeFeatureEntitiesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var purgeFeatureEntitiesModularOverrides []func(
	*cobra.Command,
	*features.PurgeFeatureEntitiesRequest,
)

func newPurgeFeatureEntities(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newPurgeFeatureEntitiesLegacy, newPurgeFeatureEntitiesModular)
}

func newPurgeFeatureEntitiesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var purgeFeatureEntitiesReq ml.PurgeFeatureEntitiesRequest
	var purgeFeatureEntitiesJson flags.JsonFlag

	var purgeFeatureEntitiesSkipWait bool
	var purgeFeatureEntitiesTimeout time.Duration

	cmd.Flags().BoolVar(&purgeFeatureEntitiesSkipWait, "no-wait", purgeFeatureEntitiesSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&purgeFeatureEntitiesTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&purgeFeatureEntitiesJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&purgeFeatureEntitiesReq.BudgetPolicyId, "budget-policy-id", purgeFeatureEntitiesReq.BudgetPolicyId, `The budget policy ID, in UUID format, used to attribute the serverless compute cost of this purge.`)
	cmd.Flags().BoolVar(&purgeFeatureEntitiesReq.DeleteRows, "delete-rows", purgeFeatureEntitiesReq.DeleteRows, `If false feature values are set to null on purge but rows are not deleted.`)
	cmd.Flags().StringVar(&purgeFeatureEntitiesReq.RequestId, "request-id", purgeFeatureEntitiesReq.RequestId, `Optional UUID4 idempotency token for the request.`)
	// TODO: map via StringToStringVar: tags

	cmd.Use = "purge-feature-entities"
	cmd.Short = `Purge feature values for entities.`
	cmd.Long = `Purge feature values for entities.

  Purge materialized feature values for specified entities.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := purgeFeatureEntitiesJson.Unmarshal(&purgeFeatureEntitiesReq)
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

		// Determine which mode to execute based on flags.
		switch {
		case purgeFeatureEntitiesSkipWait:
			wait, err := w.FeatureEngineering.PurgeFeatureEntities(ctx, purgeFeatureEntitiesReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.FeatureEngineering.GetOperation(ctx, ml.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.FeatureEngineering.PurgeFeatureEntities(ctx, purgeFeatureEntitiesReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for purge-feature-entities to complete...")

			// Wait for completion.
			opts := api.WithTimeout(purgeFeatureEntitiesTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range purgeFeatureEntitiesOverrides {
		fn(cmd, &purgeFeatureEntitiesReq)
	}

	return cmd
}

func newPurgeFeatureEntitiesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var purgeFeatureEntitiesReq features.PurgeFeatureEntitiesRequest
	var purgeFeatureEntitiesJson flags.JsonFlag

	var purgeFeatureEntitiesSkipWait bool
	var purgeFeatureEntitiesTimeout time.Duration

	cmd.Flags().BoolVar(&purgeFeatureEntitiesSkipWait, "no-wait", purgeFeatureEntitiesSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&purgeFeatureEntitiesTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&purgeFeatureEntitiesJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &purgeFeatureEntitiesReq.BudgetPolicyId, "budget-policy-id", `The budget policy ID, in UUID format, used to attribute the serverless compute cost of this purge.`)
	flags.PtrVar(cmd.Flags(), &purgeFeatureEntitiesReq.DeleteRows, "delete-rows", `If false feature values are set to null on purge but rows are not deleted.`)
	flags.PtrVar(cmd.Flags(), &purgeFeatureEntitiesReq.RequestId, "request-id", `Optional UUID4 idempotency token for the request.`)

	cmd.Use = "purge-feature-entities"
	cmd.Short = `Purge feature values for entities.`
	cmd.Long = `Purge feature values for entities.

  Purge materialized feature values for specified entities.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&purgeFeatureEntitiesJson, &purgeFeatureEntitiesReq, &climodMapping, "features/v1.PurgeFeatureEntitiesRequest")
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

		wait, err := c.PurgeFeatureEntities(ctx, purgeFeatureEntitiesReq)
		if err != nil {
			return err
		}
		if purgeFeatureEntitiesSkipWait {
			operation, err := c.GetOperation(ctx, features.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "purge-feature-entities", purgeFeatureEntitiesTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range purgeFeatureEntitiesModularOverrides {
		fn(cmd, &purgeFeatureEntitiesReq)
	}

	return cmd
}

// start trigger-materialization-set command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var triggerMaterializationSetOverrides []func(
	*cobra.Command,
	*ml.TriggerMaterializationSetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var triggerMaterializationSetModularOverrides []func(
	*cobra.Command,
	*features.TriggerMaterializationSetRequest,
)

func newTriggerMaterializationSet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "feature-engineering", newTriggerMaterializationSetLegacy, newTriggerMaterializationSetModular)
}

func newTriggerMaterializationSetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var triggerMaterializationSetReq ml.TriggerMaterializationSetRequest
	var triggerMaterializationSetJson flags.JsonFlag

	var triggerMaterializationSetSkipWait bool
	var triggerMaterializationSetTimeout time.Duration

	cmd.Flags().BoolVar(&triggerMaterializationSetSkipWait, "no-wait", triggerMaterializationSetSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&triggerMaterializationSetTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&triggerMaterializationSetJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	var materializationTimeParam string
	cmd.Flags().StringVar(&materializationTimeParam, "materialization-time", materializationTimeParam, `Time used to evaluate feature values.`)
	cmd.Flags().StringVar(&triggerMaterializationSetReq.RequestId, "request-id", triggerMaterializationSetReq.RequestId, `Idempotency token in UUID format.`)

	cmd.Use = "trigger-materialization-set MATERIALIZATION_SET_ID"
	cmd.Short = `Trigger a materialization set.`
	cmd.Long = `Trigger a materialization set.

  Requests materialization of all members of the set. The set must be nonempty
  and contain only batch materializations. Runs are allowed while automatic
  scheduling is paused. Requested runs may wait in a queue, subject to queue
  limits and expiry.

  Returns a long-running operation that completes when every requested run
  reaches a terminal state. Success requires all runs and any required online
  synchronization to succeed. Individual outcomes are available in
  MaterializationSetTriggerProgress.

  Use CancelOperation to request cancellation of this operation's unfinished
  work. Cancellation is best effort and does not undo completed writes. Online
  synchronization already in progress may continue.

  Runs use the features' configured windows and settling delay.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    MATERIALIZATION_SET_ID: The ID of the materialization set to trigger.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := triggerMaterializationSetJson.Unmarshal(&triggerMaterializationSetReq)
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
		triggerMaterializationSetReq.MaterializationSetId = args[0]

		if materializationTimeParam != "" {
			materializationTimeBytes := []byte(fmt.Sprintf("\"%s\"", materializationTimeParam))
			var materializationTimeField sdktime.Time
			err = json.Unmarshal(materializationTimeBytes, &materializationTimeField)
			if err != nil {
				return fmt.Errorf("invalid MATERIALIZATION_TIME: %s", materializationTimeParam)
			}
			triggerMaterializationSetReq.MaterializationTime = &materializationTimeField
		}

		// Determine which mode to execute based on flags.
		switch {
		case triggerMaterializationSetSkipWait:
			wait, err := w.FeatureEngineering.TriggerMaterializationSet(ctx, triggerMaterializationSetReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.FeatureEngineering.GetOperation(ctx, ml.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.FeatureEngineering.TriggerMaterializationSet(ctx, triggerMaterializationSetReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for trigger-materialization-set to complete...")

			// Wait for completion.
			opts := api.WithTimeout(triggerMaterializationSetTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range triggerMaterializationSetOverrides {
		fn(cmd, &triggerMaterializationSetReq)
	}

	return cmd
}

func newTriggerMaterializationSetModular() *cobra.Command {
	cmd := &cobra.Command{}

	var triggerMaterializationSetReq features.TriggerMaterializationSetRequest
	var triggerMaterializationSetJson flags.JsonFlag

	var triggerMaterializationSetSkipWait bool
	var triggerMaterializationSetTimeout time.Duration

	cmd.Flags().BoolVar(&triggerMaterializationSetSkipWait, "no-wait", triggerMaterializationSetSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&triggerMaterializationSetTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&triggerMaterializationSetJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	var materializationTimeParam string
	cmd.Flags().StringVar(&materializationTimeParam, "materialization-time", materializationTimeParam, `Time used to evaluate feature values.`)
	flags.PtrVar(cmd.Flags(), &triggerMaterializationSetReq.RequestId, "request-id", `Idempotency token in UUID format.`)

	cmd.Use = "trigger-materialization-set MATERIALIZATION_SET_ID"
	cmd.Short = `Trigger a materialization set.`
	cmd.Long = `Trigger a materialization set.

  Requests materialization of all members of the set. The set must be nonempty
  and contain only batch materializations. Runs are allowed while automatic
  scheduling is paused. Requested runs may wait in a queue, subject to queue
  limits and expiry.

  Returns a long-running operation that completes when every requested run
  reaches a terminal state. Success requires all runs and any required online
  synchronization to succeed. Individual outcomes are available in
  MaterializationSetTriggerProgress.

  Use CancelOperation to request cancellation of this operation's unfinished
  work. Cancellation is best effort and does not undo completed writes. Online
  synchronization already in progress may continue.

  Runs use the features' configured windows and settling delay.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    MATERIALIZATION_SET_ID: The ID of the materialization set to trigger.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&triggerMaterializationSetJson, &triggerMaterializationSetReq, &climodMapping, "features/v1.TriggerMaterializationSetRequest")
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
		triggerMaterializationSetReq.MaterializationSetId = &args[0]
		if materializationTimeParam != "" {
			materializationTimeBytes := []byte(fmt.Sprintf("\"%s\"", materializationTimeParam))
			var materializationTimeField types.Time
			err = json.Unmarshal(materializationTimeBytes, &materializationTimeField)
			if err != nil {
				return fmt.Errorf("invalid MATERIALIZATION_TIME: %s", materializationTimeParam)
			}
			triggerMaterializationSetReq.MaterializationTime = &materializationTimeField
		}

		wait, err := c.TriggerMaterializationSet(ctx, triggerMaterializationSetReq)
		if err != nil {
			return err
		}
		if triggerMaterializationSetSkipWait {
			operation, err := c.GetOperation(ctx, features.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "trigger-materialization-set", triggerMaterializationSetTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range triggerMaterializationSetModularOverrides {
		fn(cmd, &triggerMaterializationSetReq)
	}

	return cmd
}

// start update-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateFeatureOverrides []func(
	*cobra.Command,
	*ml.UpdateFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateFeatureModularOverrides []func(
	*cobra.Command,
	*features.UpdateFeatureRequest,
)

func newUpdateFeature() *cobra.Command {
	cmd := &cobra.Command{}

	var updateFeatureReq ml.UpdateFeatureRequest
	updateFeatureReq.Feature = ml.Feature{}
	var updateFeatureJson flags.JsonFlag

	cmd.Flags().Var(&updateFeatureJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateFeatureReq.Feature.Description, "description", updateFeatureReq.Feature.Description, `The description of the feature.`)
	// TODO: array: entities
	cmd.Flags().StringVar(&updateFeatureReq.Feature.FilterCondition, "filter-condition", updateFeatureReq.Feature.FilterCondition, ``)
	// TODO: array: inputs
	// TODO: complex arg: lineage_context
	// TODO: complex arg: time_window
	// TODO: complex arg: timeseries_column

	cmd.Use = "update-feature FULL_NAME UPDATE_MASK SOURCE FUNCTION"
	cmd.Short = `Update a feature's description (all other fields are immutable).`
	cmd.Long = `Update a feature's description (all other fields are immutable).

  Update a Feature.

  Arguments:
    FULL_NAME: The full three-part name (catalog, schema, name) of the feature.
    UPDATE_MASK: Fields to update. The only supported path is description.
    SOURCE: The data source of the feature.
    FUNCTION: The function by which the feature is computed.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only FULL_NAME, UPDATE_MASK as positional arguments. Provide 'full_name', 'source', 'function' in your JSON input")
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
			diags := updateFeatureJson.Unmarshal(&updateFeatureReq.Feature)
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
		updateFeatureReq.FullName = args[0]
		updateFeatureReq.UpdateMask = args[1]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &updateFeatureReq.Feature.Source)
			if err != nil {
				return fmt.Errorf("invalid SOURCE: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateFeatureReq.Feature.Function)
			if err != nil {
				return fmt.Errorf("invalid FUNCTION: %s", args[3])
			}

		}

		response, err := w.FeatureEngineering.UpdateFeature(ctx, updateFeatureReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateFeatureOverrides {
		fn(cmd, &updateFeatureReq)
	}

	return cmd
}

// start update-kafka-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateKafkaConfigOverrides []func(
	*cobra.Command,
	*ml.UpdateKafkaConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateKafkaConfigModularOverrides []func(
	*cobra.Command,
	*features.UpdateKafkaConfigRequest,
)

func newUpdateKafkaConfig() *cobra.Command {
	cmd := &cobra.Command{}

	var updateKafkaConfigReq ml.UpdateKafkaConfigRequest
	updateKafkaConfigReq.KafkaConfig = ml.KafkaConfig{}
	var updateKafkaConfigJson flags.JsonFlag

	cmd.Flags().Var(&updateKafkaConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: backfill_source
	// TODO: map via StringToStringVar: extra_options
	// TODO: complex arg: ingestion_config
	// TODO: complex arg: key_schema
	// TODO: complex arg: value_schema

	cmd.Use = "update-kafka-config NAME UPDATE_MASK BOOTSTRAP_SERVERS SUBSCRIPTION_MODE AUTH_CONFIG"
	cmd.Short = `Update a Kafka config.`
	cmd.Long = `Update a Kafka config.

  Update a Kafka config. During PrPr, Kafka configs can be read and used when
  creating features under the entire metastore. Only the creator of the Kafka
  config can delete it.

  Arguments:
    NAME: Name that uniquely identifies this Kafka config within the metastore. This
      will be the identifier used from the Feature object to reference these
      configs for a feature. Can be distinct from topic name.
    UPDATE_MASK: The list of fields to update.
    BOOTSTRAP_SERVERS: A comma-separated list of host/port pairs pointing to Kafka cluster.
    SUBSCRIPTION_MODE: Options to configure which Kafka topics to pull data from.
    AUTH_CONFIG: Authentication configuration for connection to topics.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'name', 'bootstrap_servers', 'subscription_mode', 'auth_config' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateKafkaConfigJson.Unmarshal(&updateKafkaConfigReq.KafkaConfig)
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
		updateKafkaConfigReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateKafkaConfigReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateKafkaConfigReq.KafkaConfig.BootstrapServers = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateKafkaConfigReq.KafkaConfig.SubscriptionMode)
			if err != nil {
				return fmt.Errorf("invalid SUBSCRIPTION_MODE: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[4], &updateKafkaConfigReq.KafkaConfig.AuthConfig)
			if err != nil {
				return fmt.Errorf("invalid AUTH_CONFIG: %s", args[4])
			}

		}

		response, err := w.FeatureEngineering.UpdateKafkaConfig(ctx, updateKafkaConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateKafkaConfigOverrides {
		fn(cmd, &updateKafkaConfigReq)
	}

	return cmd
}

// start update-materialization-set command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMaterializationSetOverrides []func(
	*cobra.Command,
	*ml.UpdateMaterializationSetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMaterializationSetModularOverrides []func(
	*cobra.Command,
	*features.UpdateMaterializationSetRequest,
)

func newUpdateMaterializationSet() *cobra.Command {
	cmd := &cobra.Command{}

	var updateMaterializationSetReq ml.UpdateMaterializationSetRequest
	updateMaterializationSetReq.MaterializationSet = ml.MaterializationSet{}
	var updateMaterializationSetJson flags.JsonFlag

	var updateMaterializationSetSkipWait bool
	var updateMaterializationSetTimeout time.Duration

	cmd.Flags().BoolVar(&updateMaterializationSetSkipWait, "no-wait", updateMaterializationSetSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateMaterializationSetTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateMaterializationSetJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateMaterializationSetReq.RequestId, "request-id", updateMaterializationSetReq.RequestId, `Idempotency token for the request.`)
	cmd.Flags().StringVar(&updateMaterializationSetReq.MaterializationSet.MaterializationSetId, "materialization-set-id", updateMaterializationSetReq.MaterializationSet.MaterializationSetId, `Server-assigned unique identifier for the materialization set.`)
	// TODO: array: materialized_features

	cmd.Use = "update-materialization-set MATERIALIZATION_SET_ID UPDATE_MASK"
	cmd.Short = `Update a materialization set.`
	cmd.Long = `Update a materialization set.

  Updates a materialization set. Supports changing pause settings and deleting
  materialized features from the set.

  Changes are not atomic. Some updates or deletions may succeed even if the
  operation fails. Individual outcomes are available in
  MaterializationSetUpdateProgress.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    MATERIALIZATION_SET_ID: Server-assigned unique identifier for the materialization set.
    UPDATE_MASK: The fields to update, relative to the materialization set. Supported
      values are materialized_features, *, and the pause-only paths
      materialized_features.*.cron_schedule_trigger.paused and
      materialized_features.*.table_trigger.paused.

      The materialized_features mask updates retained members and deletes
      omitted materialized features. The * mask selects all fields of the set
      and follows the same membership rules. Adding members is not supported.

      Broad masks support changing pause and notifications together. Include
      every member to preserve membership. An omitted paused is reset to
      false.

      Pause-only paths may be combined with each other, but cannot be mixed with
      materialized_features or *, whose omitted-member semantics differ.
      Each supplied member identifies an existing member by feature name, online
      store name (for online destinations), and streaming mode. Supply its
      matching cron or table trigger with paused; other settings need not be
      supplied and are ignored. The wildcard addresses supplied members, not
      array positions. Omitted members are unchanged, never deleted. Adding
      members or changing trigger types is not supported. A selected, omitted
      paused means false. Eligible automatic batch members must have a
      uniform pause value. Streaming and sawtooth members are unchanged by pause
      updates.

      Fields outside the mask are unchanged. With broad masks, trigger types and
      settings other than paused must remain unchanged in the request.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateMaterializationSetJson.Unmarshal(&updateMaterializationSetReq.MaterializationSet)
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
		updateMaterializationSetReq.MaterializationSetId = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateMaterializationSetReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateMaterializationSetSkipWait:
			wait, err := w.FeatureEngineering.UpdateMaterializationSet(ctx, updateMaterializationSetReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.FeatureEngineering.GetOperation(ctx, ml.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.FeatureEngineering.UpdateMaterializationSet(ctx, updateMaterializationSetReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-materialization-set to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateMaterializationSetTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateMaterializationSetOverrides {
		fn(cmd, &updateMaterializationSetReq)
	}

	return cmd
}

// start update-materialized-feature command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMaterializedFeatureOverrides []func(
	*cobra.Command,
	*ml.UpdateMaterializedFeatureRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMaterializedFeatureModularOverrides []func(
	*cobra.Command,
	*features.UpdateMaterializedFeatureRequest,
)

func newUpdateMaterializedFeature() *cobra.Command {
	cmd := &cobra.Command{}

	var updateMaterializedFeatureReq ml.UpdateMaterializedFeatureRequest
	updateMaterializedFeatureReq.MaterializedFeature = ml.MaterializedFeature{}
	var updateMaterializedFeatureJson flags.JsonFlag

	cmd.Flags().Var(&updateMaterializedFeatureJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateMaterializedFeatureReq.MaterializedFeature.BudgetPolicyId, "budget-policy-id", updateMaterializedFeatureReq.MaterializedFeature.BudgetPolicyId, `The ID of the budget policy used to attribute the serverless compute cost of this materialization.`)
	cmd.Flags().StringVar(&updateMaterializedFeatureReq.MaterializedFeature.CronSchedule, "cron-schedule", updateMaterializedFeatureReq.MaterializedFeature.CronSchedule, ``)
	// TODO: complex arg: cron_schedule_trigger
	// TODO: complex arg: external_trigger
	cmd.Flags().StringVar(&updateMaterializedFeatureReq.MaterializedFeature.MaterializedFeatureId, "materialized-feature-id", updateMaterializedFeatureReq.MaterializedFeature.MaterializedFeatureId, `Server-assigned unique identifier for the materialized feature.`)
	// TODO: complex arg: notifications
	// TODO: complex arg: offline_store_config
	// TODO: complex arg: online_store_config
	// TODO: complex arg: operations
	cmd.Flags().Var(&updateMaterializedFeatureReq.MaterializedFeature.PipelineScheduleState, "pipeline-schedule-state", `Deprecated: This legacy pipeline setting does not control batch job scheduling. Supported values: [ACTIVE, PAUSED, SNAPSHOT]`)
	// TODO: complex arg: streaming_mode
	// TODO: complex arg: table_trigger
	// TODO: map via StringToStringVar: tags

	cmd.Use = "update-materialized-feature MATERIALIZED_FEATURE_ID UPDATE_MASK FEATURE_NAME"
	cmd.Short = `Update a materialized feature.`
	cmd.Long = `Update a materialized feature.

  Updates a materialized feature.

  Arguments:
    MATERIALIZED_FEATURE_ID: Server-assigned unique identifier for the materialized feature.
    UPDATE_MASK: The fields to update. Only pipeline_schedule_state is supported.
    FEATURE_NAME: The full name of the feature in Unity Catalog.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only MATERIALIZED_FEATURE_ID, UPDATE_MASK as positional arguments. Provide 'feature_name' in your JSON input")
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
			diags := updateMaterializedFeatureJson.Unmarshal(&updateMaterializedFeatureReq.MaterializedFeature)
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
		updateMaterializedFeatureReq.MaterializedFeatureId = args[0]
		updateMaterializedFeatureReq.UpdateMask = args[1]
		if !cmd.Flags().Changed("json") {
			updateMaterializedFeatureReq.MaterializedFeature.FeatureName = args[2]
		}

		response, err := w.FeatureEngineering.UpdateMaterializedFeature(ctx, updateMaterializedFeatureReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateMaterializedFeatureOverrides {
		fn(cmd, &updateMaterializedFeatureReq)
	}

	return cmd
}

// start update-stream command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateStreamOverrides []func(
	*cobra.Command,
	*ml.UpdateStreamRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateStreamModularOverrides []func(
	*cobra.Command,
	*features.UpdateStreamRequest,
)

func newUpdateStream() *cobra.Command {
	cmd := &cobra.Command{}

	var updateStreamReq ml.UpdateStreamRequest
	updateStreamReq.Stream = ml.Stream{}
	var updateStreamJson flags.JsonFlag

	cmd.Flags().Var(&updateStreamJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateStreamReq.Stream.Description, "description", updateStreamReq.Stream.Description, `User-provided description.`)
	// TODO: array: excluded_columns
	cmd.Flags().StringVar(&updateStreamReq.Stream.RecordTypeFilter, "record-type-filter", updateStreamReq.Stream.RecordTypeFilter, `Optional SQL predicate to filter which record types from a streaming channel (e.g.`)

	cmd.Use = "update-stream NAME UPDATE_MASK SOURCE_CONFIG CONNECTION_CONFIG SCHEMA_CONFIG INGESTION_CONFIG"
	cmd.Short = `Update a Stream.`
	cmd.Long = `Update a Stream.

  Update a Stream. Only fields listed in update_mask are mutated.

  Arguments:
    NAME: Full three-part (catalog.schema.stream) name of the stream.
    UPDATE_MASK: The list of fields to update.
    SOURCE_CONFIG: Source-specific configuration. Determines the streaming platform source.
    CONNECTION_CONFIG: Specifies how to connect and authenticate to the stream platform.
    SCHEMA_CONFIG: Schema definitions for the stream, provided either directly on the Stream
      or resolved from an external schema registry through a UC Connection.
    INGESTION_CONFIG: Configuration for streaming data ingestion: the managed table storing an
      offline copy of forward fill data and optional historical backfill.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'name', 'source_config', 'connection_config', 'schema_config', 'ingestion_config' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(6)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateStreamJson.Unmarshal(&updateStreamReq.Stream)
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
		updateStreamReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateStreamReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &updateStreamReq.Stream.SourceConfig)
			if err != nil {
				return fmt.Errorf("invalid SOURCE_CONFIG: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateStreamReq.Stream.ConnectionConfig)
			if err != nil {
				return fmt.Errorf("invalid CONNECTION_CONFIG: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[4], &updateStreamReq.Stream.SchemaConfig)
			if err != nil {
				return fmt.Errorf("invalid SCHEMA_CONFIG: %s", args[4])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[5], &updateStreamReq.Stream.IngestionConfig)
			if err != nil {
				return fmt.Errorf("invalid INGESTION_CONFIG: %s", args[5])
			}

		}

		response, err := w.FeatureEngineering.UpdateStream(ctx, updateStreamReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateStreamOverrides {
		fn(cmd, &updateStreamReq)
	}

	return cmd
}

// end service FeatureEngineering
