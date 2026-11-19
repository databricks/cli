package phases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/bundle/deploy/lock"
	"github.com/databricks/cli/bundle/deploy/snapshot"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

type BindOptions struct {
	AutoApprove bool
	// Group is the bundle resource group, e.g. "jobs".
	Group       string
	ResourceKey string
	ResourceId  string
}

// bindingHistory keeps the recorder alive through the remote state upload.
type bindingHistory struct {
	name   string
	buffer *dms.OperationBuffer
}

func Bind(ctx context.Context, b *bundle.Bundle, opts *BindOptions, stateDesc *statemgmt.StateDesc) {
	log.Info(ctx, "Phase: bind")
	engine := stateDesc.Engine

	// Asked up front so the enrollment check overlaps the lock acquisition.
	recordsHistory := RecordsDeploymentHistory(ctx, b)

	bundle.ApplyContext(ctx, b, lock.Acquire(lock.GoalBind))
	if logdiag.HasError(ctx) {
		return
	}

	var history *bindingHistory
	var historyErr error
	defer func() {
		// As deploy's CompleteVersion does, a failed history upload fails the version even though the
		// bind itself succeeded: the service does not hold what the state file does.
		completeBindingHistory(ctx, b, history, historyErr == nil && !logdiag.HasError(ctx))
		bundle.ApplyContext(ctx, b, lock.Release(lock.GoalBind))
	}()

	// The terraform engine was removed in v1.20.0. bind does not migrate on its own, so a
	// terraform state means the user must migrate first (via "bundle deploy").
	if !engine.IsDirect() {
		logdiag.LogError(ctx, errors.New(TerraformStateRemovedMessage))
		return
	}

	// In immutable sync mode, translated paths reference the snapshot (an internal resource,
	// see resources.SnapshotFullPathRef) that only snapshot.PlanUpload registers in the config.
	// The plans below cannot resolve those references without it, so register it as plan and
	// deploy do.
	if b.IsImmutableFolder() {
		bundle.ApplyContext(ctx, b, snapshot.PlanUpload(snapshot.PlanUploadOptions{Clean: true}))
		if logdiag.HasError(ctx) {
			return
		}
	}

	// Direct engine: import into temp state, run plan, check for changes.
	resourceKey := fmt.Sprintf("resources.%s.%s", opts.Group, opts.ResourceKey)
	_, statePath := b.StateFilenameDirect(ctx)

	result, err := b.DeploymentBundle.Bind(ctx, b.WorkspaceClient(ctx), &b.Config, statePath, resourceKey, opts.ResourceId, historyChoice(ctx, <-recordsHistory, "bind"))
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	// If there are changes and auto-approve is not set, show plan and ask for confirmation
	if result.HasChanges && !opts.AutoApprove {
		// Display the planned changes for the bound resource
		cmdio.LogString(ctx, fmt.Sprintf("Plan: %s %s", result.Action, resourceKey))

		// Show details of what will change
		if result.Plan != nil {
			if entry, ok := result.Plan.Plan[resourceKey]; ok && entry != nil && len(entry.Changes) > 0 {
				cmdio.LogString(ctx, "\nChanges detected:")
				for _, field := range slices.Sorted(maps.Keys(entry.Changes)) {
					change := entry.Changes[field]
					if change.Action != deployplan.Skip {
						cmdio.LogString(ctx, fmt.Sprintf("  ~ %s: %v -> %v", field, jsonDump(ctx, change.Remote, field), jsonDump(ctx, change.New, field)))
					}
				}
				cmdio.LogString(ctx, "")
			}
		}

		if !cmdio.IsPromptSupported(ctx) {
			result.Cancel()
			logdiag.LogError(ctx, fmt.Errorf("this bind operation requires user confirmation, but the current console does not support prompting.\nTo proceed, use --auto-approve after reviewing the plan above.%s", agent.AgentNotice()))
			return
		}

		ans, err := cmdio.AskYesOrNo(ctx, "Confirm import changes? Changes will be remotely applied only after running 'bundle deploy'.")
		if err != nil {
			result.Cancel()
			logdiag.LogError(ctx, err)
			return
		}
		if !ans {
			result.Cancel()
			logdiag.LogError(ctx, errors.New("import aborted"))
			return
		}
	}

	// Finalize: record the bound resource in the state
	err = b.DeploymentBundle.FinalizeBind(ctx, b.WorkspaceClient(ctx), result)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	history, historyErr = recordBindHistory(ctx, b, resourceKey, result.DMSMetadata)
	if historyErr != nil {
		log.Warnf(ctx, "Failed to record deployment history for bind: %s", historyErr)
	}

	statemgmt.PushResourcesState(ctx, b)
}

// historyChoice turns the enrollment answer into the marker decision for bind and unbind. A failed
// check gives nil, so the state keeps recording or not as it did; deploy skips recording instead,
// but an unbind that stopped recording would leave the service listing the resource for good.
func historyChoice(ctx context.Context, decision HistoryDecision, command string) *bool {
	if decision.Err != nil {
		log.Warnf(ctx, "Could not check whether this workspace records deployment history, so this %s records it only if the bundle already did: %s", command, decision.Err)
		return nil
	}
	return &decision.Records
}

// completeBindingHistory completes the recorded version after the remote state upload.
func completeBindingHistory(ctx context.Context, b *bundle.Bundle, history *bindingHistory, success bool) {
	if history == nil {
		return
	}
	history.buffer.Stop()
	reason := bundledeployments.VersionCompleteVersionCompleteFailure
	if success {
		reason = bundledeployments.VersionCompleteVersionCompleteSuccess
	}
	ctx, cancel := dms.BestEffortContext(ctx)
	defer cancel()
	_, err := retry.With(ctx, retry.IsTransient, func(context.Context) (*bundledeployments.Version, error) {
		return b.WorkspaceClient(ctx).BundleDeployments.CompleteVersion(ctx, bundledeployments.CompleteVersionRequest{
			Name:             history.name,
			CompletionReason: reason,
		})
	})
	if err != nil {
		log.Warnf(ctx, "Failed to complete deployment history version: %s", budgetError(ctx, err))
	}
}

// budgetError names the budget when it is what ended the request: the SDK otherwise reports only
// the last response, and libs/retry only the cancellation.
func budgetError(ctx context.Context, err error) error {
	if ctx.Err() == nil {
		return err
	}
	return fmt.Errorf("gave up after %s: %w", dms.BestEffortTimeout(ctx), err)
}

func jsonDump(ctx context.Context, v any, field string) string {
	b, err := json.Marshal(v)
	if err != nil {
		log.Warnf(ctx, "Cannot marshal %s: %s", field, err)
		return "??"
	}
	return string(b)
}

func Unbind(ctx context.Context, b *bundle.Bundle, group, resourceKey string, engine engine.EngineType) {
	log.Info(ctx, "Phase: unbind")

	recordsHistory := RecordsDeploymentHistory(ctx, b)

	bundle.ApplyContext(ctx, b, lock.Acquire(lock.GoalUnbind))
	if logdiag.HasError(ctx) {
		return
	}

	var history *bindingHistory
	var historyErr error
	defer func() {
		// Same rule as bind: a failed history upload fails the version, not the unbind.
		completeBindingHistory(ctx, b, history, historyErr == nil && !logdiag.HasError(ctx))
		bundle.ApplyContext(ctx, b, lock.Release(lock.GoalUnbind))
	}()

	// The terraform engine was removed in v1.20.0. unbind does not migrate on its own, so a
	// terraform state means the user must migrate first (via "bundle deploy").
	if !engine.IsDirect() {
		logdiag.LogError(ctx, errors.New(TerraformStateRemovedMessage))
		return
	}

	fullResourceKey := fmt.Sprintf("resources.%s.%s", group, resourceKey)
	_, statePath := b.StateFilenameDirect(ctx)
	metadata, err := b.DeploymentBundle.Unbind(ctx, statePath, fullResourceKey, historyChoice(ctx, <-recordsHistory, "unbind"))
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	history, historyErr = recordUnbindHistory(ctx, b, metadata)
	if historyErr != nil {
		log.Warnf(ctx, "Failed to record deployment history for unbind: %s", historyErr)
	}

	statemgmt.PushResourcesState(ctx, b)
}

// recordUnbindHistory publishes a committed unbinding when DMS metadata was requested: one
// operation per removed entry, recorded without state, which is how the service learns the
// resource left the deployment. The workspace resources themselves are untouched.
func recordUnbindHistory(ctx context.Context, b *bundle.Bundle, metadata *direct.DMSUnbindMetadata) (*bindingHistory, error) {
	if metadata == nil {
		return nil, nil
	}
	staged := make([]bundledeployments.StagedOperation, 0, len(metadata.Removed))
	for _, key := range metadata.Removed {
		staged = append(staged, bundledeployments.StagedOperation{
			ResourceKey: strings.TrimPrefix(key, dms.StatePrefix),
			ActionType:  bundledeployments.OperationActionTypeOperationActionTypeUpdate,
		})
	}
	history, err := createBindingVersion(ctx, b, metadata.Serial, staged)
	if err != nil {
		return nil, err
	}
	// No state means the resource left the deployment, and the update then carries no id.
	for _, key := range metadata.Removed {
		history.buffer.RecordOperation(ctx, key, false, "", nil)
	}
	return history, history.buffer.Drain(ctx)
}

// recordBindHistory publishes a committed binding when DMS metadata was requested.
func recordBindHistory(ctx context.Context, b *bundle.Bundle, resourceKey string, metadata *direct.DMSBindMetadata) (*bindingHistory, error) {
	if metadata == nil {
		return nil, nil
	}
	entry := metadata.ResourceState
	state, err := json.Marshal(dstate.RecordedState{State: entry.State, DependsOn: entry.DependsOn})
	if err != nil {
		return nil, err
	}
	history, err := createBindingVersion(ctx, b, metadata.Serial, []bundledeployments.StagedOperation{{
		ResourceKey: strings.TrimPrefix(resourceKey, dms.StatePrefix),
		ActionType:  bundledeployments.OperationActionTypeOperationActionTypeUpdate,
	}})
	if err != nil {
		return nil, err
	}
	history.buffer.RecordOperation(ctx, resourceKey, false, entry.ID, state)
	return history, history.buffer.Drain(ctx)
}

// createBindingVersion claims a history version for the staged binding operations. Each request
// gets its own budget, so a slow read cannot leave a write with almost none and have it canceled
// after the service applied it.
func createBindingVersion(ctx context.Context, b *bundle.Bundle, serial int, staged []bundledeployments.StagedOperation) (*bindingHistory, error) {
	w := b.WorkspaceClient(ctx)
	lookupCtx, cancel := dms.BestEffortContext(ctx)
	defer cancel()
	deploymentID, current, err := dms.FetchDeployment(lookupCtx, w, b.Config.Workspace.StatePath)
	if err != nil {
		return nil, budgetError(lookupCtx, err)
	}
	previous := ""
	if current != nil {
		previous = current.LastVersionId
	}
	next, err := dms.NextVersion(previous)
	if err != nil {
		return nil, err
	}
	// Deploy owns existing metadata; binding does not publish pending config changes.
	if current == nil {
		createCtx, cancel := dms.BestEffortContext(ctx)
		defer cancel()
		// The deploy lock creates the state folder the deployment node goes in. Development mode
		// turns the lock off, and bind pushes state only after recording, so create it here.
		if !b.Config.Bundle.Deployment.Lock.IsEnabled() {
			if err := w.Workspace.MkdirsByPath(createCtx, dms.CleanPath(b.Config.Workspace.StatePath)); err != nil {
				return nil, budgetError(createCtx, fmt.Errorf("failed to create deployment: %w", err))
			}
		}
		deploymentID, err = createDeployment(createCtx, b, deploymentMetadataForBind(b))
		if err != nil {
			return nil, budgetError(createCtx, err)
		}
	}
	// The bind already bumped the serial, so that is this version's number unless the service is
	// further ahead; it never falls behind either counter.
	versionID := max(next, serial)
	// No auto-deploy attempt: auto-deploy only runs bundle deploy.
	versionCtx, cancel := dms.BestEffortContext(ctx)
	defer cancel()
	version, err := createHistoryVersion(versionCtx, b, deploymentID, versionID, previous, dms.VersionTypeDeploy, "", staged)
	if err != nil {
		return nil, budgetError(versionCtx, err)
	}
	// The buffer keeps the unbounded ctx: it has its own drain budget and heartbeat.
	if !cmdctx.HasWorkspaceClient(ctx) {
		ctx = cmdctx.SetWorkspaceClient(ctx, b.WorkspaceClient(ctx))
	}
	return &bindingHistory{
		name: version.Name,
		buffer: dms.StartOperationBuffer(ctx, deploymentID, versionID, dms.BufferOptions{
			BestEffort:           true,
			StagedOperationCount: len(staged),
		}),
	}, nil
}
