package serving_endpoints

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/spf13/cobra"
)

// waitProgress reports progress while create or update-config waits for the
// endpoint to finish updating.
//
// The generated wait only shows state.config_update, which stays IN_PROGRESS
// for the whole deployment. Each served entity carries a more useful
// deployment_state_message (for example "Container image creation in progress"
// or "Provisioning"), so we show that instead, with the time waited so far.
//
// A spinner prints nothing when stderr is not a terminal, which left agents and
// CI with no output for the full deployment. In that case we print one line to
// stderr each time the message changes. Stdout is unchanged either way.
type waitProgress struct {
	start   time.Time
	now     func() time.Time
	spinner interface {
		Update(string)
		Close()
	}
	last string
	// endpoint is the most recent poll result, used to explain a failed wait.
	endpoint *serving.ServingEndpointDetailed
}

func newWaitProgress(ctx context.Context) *waitProgress {
	p := &waitProgress{start: time.Now(), now: time.Now}
	if cmdio.GetInteractiveMode(ctx) != cmdio.InteractiveModeNone {
		p.spinner = cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
	}
	return p
}

func (p *waitProgress) report(ctx context.Context, i *serving.ServingEndpointDetailed) {
	p.endpoint = i
	msg := endpointProgressMessage(i)
	if p.spinner != nil {
		p.spinner.Update(msg)
		return
	}
	// Without a spinner, print a line only when the message changes, not on every
	// poll. Skip the final poll: the update is done and the result follows on
	// stdout, so commands that finish immediately print exactly what they used to.
	if i.State != nil && i.State.ConfigUpdate == serving.EndpointStateConfigUpdateNotUpdating {
		return
	}
	if msg != p.last {
		p.last = msg
		elapsed := p.now().Sub(p.start).Truncate(time.Second)
		cmdio.LogProgress(ctx, fmt.Sprintf("%s (%s)", msg, elapsed))
	}
}

func (p *waitProgress) close() {
	if p.spinner != nil {
		p.spinner.Close()
	}
}

// explain adds what the last poll said about each served entity to a failed or
// timed-out wait, with the commands that show its logs. The generated error is
// only "failed to reach NOT_UPDATING, got UPDATE_FAILED", even when an entity's
// state already names the cause (for example a pip resolution failure), and in
// a terminal the spinner that showed that state is gone by then.
func (p *waitProgress) explain(cmd *cobra.Command, endpointName string, err error) error {
	if !isWaitFailure(err, p.endpoint) {
		return err
	}
	profile := ""
	if f := cmd.Flag("profile"); f != nil && f.Value.String() != "" {
		profile = " --profile " + f.Value.String()
	}
	var details []string
	for _, e := range servedEntities(p.endpoint) {
		state := entityState(e)
		if e.Name == "" || state == "" {
			continue
		}
		details = append(details,
			fmt.Sprintf("%s: %s", e.Name, state),
			fmt.Sprintf("  build logs:  databricks serving-endpoints build-logs %s %s%s", endpointName, e.Name, profile),
			fmt.Sprintf("  server logs: databricks serving-endpoints logs %s %s%s", endpointName, e.Name, profile))
	}
	if len(details) == 0 {
		return err
	}
	return fmt.Errorf("%w\n%s", err, strings.Join(details, "\n"))
}

// isWaitFailure reports whether err ended the wait because of the update: the
// timeout passed, or the last poll showed the update failed. Any other halted
// poll (an API error, or a transport error such as a dropped connection or
// Ctrl-C) says nothing about the update, and the last poll's entities may be
// stale then, so the error is returned unchanged.
func isWaitFailure(err error, last *serving.ServingEndpointDetailed) bool {
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); ok {
		return true
	}
	if last == nil || last.State == nil {
		return false
	}
	status := last.State.ConfigUpdate
	return status == serving.EndpointStateConfigUpdateUpdateFailed || status == serving.EndpointStateConfigUpdateUpdateCanceled
}

// servedEntities returns the entities of the pending config. The active config
// describes the endpoint only once no update is running, so it is used then.
func servedEntities(i *serving.ServingEndpointDetailed) []serving.ServedEntityOutput {
	switch {
	case i == nil:
		return nil
	case i.PendingConfig != nil:
		return i.PendingConfig.ServedEntities
	case i.Config != nil && i.State != nil && i.State.ConfigUpdate == serving.EndpointStateConfigUpdateNotUpdating:
		return i.Config.ServedEntities
	}
	return nil
}

// entityState is the entity's deployment message, or its deployment state when
// it has no message.
func entityState(e serving.ServedEntityOutput) string {
	if e.State == nil {
		return ""
	}
	if e.State.DeploymentStateMessage != "" {
		return e.State.DeploymentStateMessage
	}
	return string(e.State.Deployment)
}

// endpointProgressMessage describes where the endpoint is in its update. It
// prefers the per-entity state of the served entities, and otherwise falls back
// to the generated "current status" text.
func endpointProgressMessage(i *serving.ServingEndpointDetailed) string {
	var parts []string
	for _, e := range servedEntities(i) {
		state := entityState(e)
		if state == "" {
			continue
		}
		if e.Name != "" {
			state = e.Name + ": " + state
		}
		parts = append(parts, state)
	}
	if len(parts) > 0 {
		return strings.Join(parts, "; ")
	}
	var status serving.EndpointStateConfigUpdate
	if i != nil && i.State != nil {
		status = i.State.ConfigUpdate
	}
	return fmt.Sprintf("current status: %s", status)
}

// unmarshalJSONFlag applies --json to req the same way the generated command
// does, including rendering non-fatal diagnostics such as unknown fields.
func unmarshalJSONFlag(cmd *cobra.Command, req any) error {
	if !cmd.Flags().Changed("json") {
		return nil
	}
	jsonFlag, ok := cmd.Flags().Lookup("json").Value.(*flags.JsonFlag)
	if !ok {
		return errors.New("unexpected type for --json flag")
	}
	diags := jsonFlag.Unmarshal(req)
	if diags.HasError() {
		return diags.Error()
	}
	if len(diags) > 0 {
		return cmdio.RenderDiagnostics(cmd.Context(), diags)
	}
	return nil
}

func waitFlags(cmd *cobra.Command) (skipWait bool, timeout time.Duration, err error) {
	skipWait, err = cmd.Flags().GetBool("no-wait")
	if err != nil {
		return false, 0, err
	}
	timeout, err = cmd.Flags().GetDuration("timeout")
	return skipWait, timeout, err
}

const waitHelp = `

  By default this command waits until the endpoint finishes updating (up to
  --timeout, 20m by default), printing each served entity's deployment state
  to stderr. Use --no-wait to return immediately, then check progress with
  "databricks serving-endpoints get NAME".`

// waitAndRender waits for a create or update-config to settle, showing progress
// while it does, and renders the endpoint. With --no-wait it renders the response
// as soon as the request is accepted.
func waitAndRender(cmd *cobra.Command, name string, wait *serving.WaitGetServingEndpointNotUpdating[serving.ServingEndpointDetailed], skipWait bool, timeout time.Duration) error {
	ctx := cmd.Context()
	if skipWait {
		return cmdio.Render(ctx, wait.Response)
	}
	p := newWaitProgress(ctx)
	info, err := wait.OnProgress(func(i *serving.ServingEndpointDetailed) {
		p.report(ctx, i)
	}).GetWithTimeout(timeout)
	p.close()
	if err != nil {
		return p.explain(cmd, name, err)
	}
	return cmdio.Render(ctx, info)
}

func createOverride(createCmd *cobra.Command, createReq *serving.CreateServingEndpoint) {
	createCmd.Long += waitHelp
	createCmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if err := unmarshalJSONFlag(cmd, createReq); err != nil {
			return err
		}
		if !cmd.Flags().Changed("json") {
			createReq.Name = args[0]
		}
		skipWait, timeout, err := waitFlags(cmd)
		if err != nil {
			return err
		}

		wait, err := w.ServingEndpoints.Create(ctx, *createReq)
		if err != nil {
			return err
		}
		return waitAndRender(cmd, createReq.Name, wait, skipWait, timeout)
	}
}

func updateConfigOverride(updateConfigCmd *cobra.Command, updateConfigReq *serving.EndpointCoreConfigInput) {
	updateConfigCmd.Long += waitHelp
	updateConfigCmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if err := unmarshalJSONFlag(cmd, updateConfigReq); err != nil {
			return err
		}
		updateConfigReq.Name = args[0]
		skipWait, timeout, err := waitFlags(cmd)
		if err != nil {
			return err
		}

		wait, err := w.ServingEndpoints.UpdateConfig(ctx, *updateConfigReq)
		if err != nil {
			return err
		}
		return waitAndRender(cmd, updateConfigReq.Name, wait, skipWait, timeout)
	}
}

func init() {
	createOverrides = append(createOverrides, createOverride)
	updateConfigOverrides = append(updateConfigOverrides, updateConfigOverride)
}
