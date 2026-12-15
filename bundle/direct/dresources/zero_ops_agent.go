package dresources

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

// ResourceZeroOpsAgent manages Genie ZeroOps Agents.
type ResourceZeroOpsAgent struct {
	client *databricks.WorkspaceClient
}

var (
	zeroOpsRunAsPath         = structpath.MustParsePath("run_as")
	zeroOpsNotificationsPath = structpath.MustParsePath("notifications")
)

func (*ResourceZeroOpsAgent) New(client *databricks.WorkspaceClient) *ResourceZeroOpsAgent {
	return &ResourceZeroOpsAgent{client: client}
}

func (*ResourceZeroOpsAgent) PrepareState(input *resources.ZeroOpsAgent) *resources.ZeroOpsAgentConfig {
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	if input.Scope != nil {
		for _, selector := range input.Scope.Include {
			if tag := selector.Tag; tag != nil {
				tag.Key = strings.TrimSpace(tag.Key)
				tag.Value = strings.TrimSpace(tag.Value)
			}
		}
	}
	return &input.ZeroOpsAgentConfig
}

func (*ResourceZeroOpsAgent) KeyedSlices() map[string]any {
	return map[string]any{
		"notifications": func(s zeroops.EventSubscription) (string, string) {
			return "event_type", string(s.EventType)
		},
		"notifications[*].receivers": func(r zeroops.Receiver) (string, string) {
			return "destination_id", r.DestinationId
		},
	}
}

func (r *ResourceZeroOpsAgent) getAgent(ctx context.Context, id string) (*zeroops.ZeroOpsAgent, error) {
	return r.client.ZeroOps.GetZeroOpsAgent(ctx, zeroops.GetZeroOpsAgentRequest{
		Name: resources.ZeroOpsAgentNamePrefix + id,
	})
}

func (r *ResourceZeroOpsAgent) DoRead(ctx context.Context, id string) (*resources.ZeroOpsAgentConfig, error) {
	agent, err := r.getAgent(ctx, id)
	if err != nil {
		return nil, err
	}
	subscription, err := r.client.ZeroOps.GetZeroOpsAgentNotificationSubscription(ctx, zeroops.GetZeroOpsAgentNotificationSubscriptionRequest{
		Name: agent.Name + "/notificationSubscription",
	})
	if err != nil {
		return nil, zeroOpsNotificationError("read", err)
	}
	remote := responseToZeroOpsAgentConfig(agent)
	remote.Notifications = subscription.EventSubscriptions
	return remote, nil
}

func responseToZeroOpsAgentConfig(agent *zeroops.ZeroOpsAgent) *resources.ZeroOpsAgentConfig {
	return &resources.ZeroOpsAgentConfig{
		ZeroOpsAgent:   *agent,
		ZeroOpsAgentId: strings.TrimPrefix(agent.Name, resources.ZeroOpsAgentNamePrefix),
		Notifications:  nil,
	}
}

// Omitting run_as leaves the existing identity alone. Config sync can still
// import an identity changed in the workspace since the last deployment.
func (*ResourceZeroOpsAgent) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *resources.ZeroOpsAgentConfig) error {
	if change.Action == deployplan.Update && path.HasPrefix(zeroOpsRunAsPath) && change.New == nil {
		change.Action = deployplan.Skip
		change.Reason = deployplan.ReasonUnmanaged
		if change.Remote != nil && !structdiff.IsEqual(change.Old, change.Remote) {
			change.Reason = deployplan.ReasonRemoteAddition
		}
	}
	return nil
}

// DoCreate can recover a lost response only when the bundle chooses the ID.
func (r *ResourceZeroOpsAgent) DoCreate(ctx context.Context, config *resources.ZeroOpsAgentConfig) (string, *resources.ZeroOpsAgentConfig, error) {
	// The API requires run_as on create. Record it in state so config sync
	// can distinguish the initial deployer from a later workspace edit.
	if config.RunAs.UserName == "" && config.RunAs.ServicePrincipalName == "" {
		user := currentUser(ctx)
		if iamutil.IsServicePrincipalName(user) {
			config.RunAs.ServicePrincipalName = user
		} else {
			config.RunAs.UserName = user
		}
	}

	create := func(ctx context.Context) (*zeroops.ZeroOpsAgent, error) {
		return r.client.ZeroOps.CreateZeroOpsAgent(ctx, zeroops.CreateZeroOpsAgentRequest{
			ZeroOpsAgent:    config.ZeroOpsAgent,
			ZeroOpsAgentId:  config.ZeroOpsAgentId,
			ForceSendFields: nil,
		})
	}
	start := time.Now()
	resp, err := create(ctx)
	if err != nil && config.ZeroOpsAgentId != "" {
		resp, err = recoverCreate(ctx, createRecovery[zeroops.ZeroOpsAgent, *zeroops.ZeroOpsAgent]{
			name:  "ZeroOps agent " + config.ZeroOpsAgentId,
			start: start,
			get: func(ctx context.Context) (*zeroops.ZeroOpsAgent, error) {
				return r.getAgent(ctx, config.ZeroOpsAgentId)
			},
			createTime:      func(found *zeroops.ZeroOpsAgent) (time.Time, bool) { return sdkTime(found.CreateTime) },
			alreadyExists:   isAlreadyExists,
			createdByCaller: nil,
			use:             useFound[zeroops.ZeroOpsAgent],
			create:          repeatCreate(create),
		}, err)
	}
	if err != nil {
		return "", nil, err
	}
	remote := responseToZeroOpsAgentConfig(resp)
	if len(config.Notifications) > 0 {
		remote.Notifications, err = r.setNotifications(ctx, resp.Name, config.Notifications)
		if err != nil {
			// Return the created ID so the next deploy retries only the missing subscription.
			config.Notifications = nil
			logdiag.LogError(ctx, fmt.Errorf("created %s but could not configure notifications: %w", ResourceKey(ctx), err))
		}
	}
	return remote.ZeroOpsAgentId, remote, nil
}

func (r *ResourceZeroOpsAgent) DoUpdate(ctx context.Context, id string, config *resources.ZeroOpsAgentConfig, entry *PlanEntry) (*resources.ZeroOpsAgentConfig, error) {
	var agentChanged, notificationsChanged bool
	for field, change := range entry.Changes {
		if change.Action == deployplan.Skip {
			continue
		}
		path, err := structpath.ParsePath(field)
		if err != nil {
			return nil, err
		}
		if path.HasPrefix(zeroOpsNotificationsPath) {
			notificationsChanged = true
		} else {
			agentChanged = true
		}
	}

	if !agentChanged && !notificationsChanged {
		return nil, nil
	}
	previous, ok := entry.RemoteState.(*resources.ZeroOpsAgentConfig)
	if !ok {
		return nil, fmt.Errorf("internal error: unexpected remote state type %T", entry.RemoteState)
	}
	remote := *previous
	if agentChanged {
		agent, err := r.updateAgent(ctx, id, config, entry)
		if err != nil {
			return nil, err
		}
		remote.ZeroOpsAgent = *agent
	}
	if notificationsChanged {
		subscriptions, err := r.setNotifications(ctx, resources.ZeroOpsAgentNamePrefix+id, config.Notifications)
		if err != nil {
			return nil, fmt.Errorf("cannot update notifications: %w", err)
		}
		remote.Notifications = subscriptions
	}
	// Keep the effective identity in state even when the update omitted it.
	config.RunAs = remote.RunAs
	return &remote, nil
}

func (r *ResourceZeroOpsAgent) updateAgent(ctx context.Context, id string, config *resources.ZeroOpsAgentConfig, entry *PlanEntry) (*zeroops.ZeroOpsAgent, error) {
	paths := []string{"automatic_maintenance", "custom_instructions_path", "description", "display_name", "pause_status", "scope"}
	// The API rejects resending another user's identity even when it hasn't changed.
	if entry.Changes.HasChange(zeroOpsRunAsPath) {
		paths = append(paths, "run_as")
	}
	return r.client.ZeroOps.UpdateZeroOpsAgent(ctx, zeroops.UpdateZeroOpsAgentRequest{
		Name:         resources.ZeroOpsAgentNamePrefix + id,
		UpdateMask:   fieldmask.FieldMask{Paths: paths},
		ZeroOpsAgent: config.ZeroOpsAgent,
	})
}

func (r *ResourceZeroOpsAgent) setNotifications(ctx context.Context, agentName string, events []zeroops.EventSubscription) ([]zeroops.EventSubscription, error) {
	name := agentName + "/notificationSubscription"
	subscription, err := r.client.ZeroOps.UpdateZeroOpsAgentNotificationSubscription(ctx, zeroops.UpdateZeroOpsAgentNotificationSubscriptionRequest{
		Name: name,
		ZeroOpsAgentNotificationSubscription: zeroops.ZeroOpsAgentNotificationSubscription{
			Name:               name,
			EventSubscriptions: events,
			ForceSendFields:    nil,
		},
		// The SDK omits empty lists. The mask still replaces the subscription, clearing all receivers.
		UpdateMask: fieldmask.FieldMask{Paths: []string{"event_subscriptions"}},
	})
	if err != nil {
		return nil, err
	}
	return subscription.EventSubscriptions, nil
}

func zeroOpsNotificationError(operation string, err error) error {
	// A missing or inaccessible subscription does not mean the agent is gone or should be unbound.
	if apierr.IsMissing(err) || errors.Is(err, apierr.ErrPermissionDenied) {
		return fmt.Errorf("cannot %s notifications: %s", operation, err.Error())
	}
	return fmt.Errorf("cannot %s notifications: %w", operation, err)
}

// DoDelete also permanently removes the insights the agent has produced.
func (r *ResourceZeroOpsAgent) DoDelete(ctx context.Context, id string, _ *resources.ZeroOpsAgentConfig) error {
	name := resources.ZeroOpsAgentNamePrefix + id
	// Deleting an agent does not clear its notification subscription.
	if _, err := r.setNotifications(ctx, name, nil); err != nil {
		return zeroOpsNotificationError("clear", err)
	}
	err := r.client.ZeroOps.DeleteZeroOpsAgent(ctx, zeroops.DeleteZeroOpsAgentRequest{
		Name: name,
	})
	// Keep the agent bound on a 403 so a redeploy can restore the receivers declared in the bundle.
	if errors.Is(err, apierr.ErrPermissionDenied) {
		return fmt.Errorf("cannot delete agent after clearing notifications: %s", err.Error())
	}
	return err
}
