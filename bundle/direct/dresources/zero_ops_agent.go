package dresources

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/retry"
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

func (r *ResourceZeroOpsAgent) DoCreate(ctx context.Context, config *resources.ZeroOpsAgentConfig) (string, *resources.ZeroOpsAgentConfig, error) {
	id := config.ZeroOpsAgentId
	if id == "" {
		// Reuse the same ID across retries if the create response is lost.
		id = "dabs-" + uuid.New().String()
	}
	create := func(ctx context.Context) (*zeroops.ZeroOpsAgent, error) {
		return r.client.ZeroOps.CreateZeroOpsAgent(ctx, zeroops.CreateZeroOpsAgentRequest{
			ZeroOpsAgent:    config.ZeroOpsAgent,
			ZeroOpsAgentId:  id,
			ForceSendFields: nil,
		})
	}
	start := time.Now()
	resp, err := create(ctx)
	if err != nil {
		resp, err = recoverCreate(ctx, createRecovery[zeroops.ZeroOpsAgent, *zeroops.ZeroOpsAgent]{
			name:  "ZeroOps agent " + id,
			start: start,
			get: func(ctx context.Context) (*zeroops.ZeroOpsAgent, error) {
				return r.getAgent(ctx, id)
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
		remote.Notifications, err = r.setNotificationsWithRetry(ctx, resp.Name, config.Notifications)
		if err != nil {
			partial := *config
			partial.Notifications = nil
			return "", nil, createdPartially(remote.ZeroOpsAgentId, &partial, "configuring notifications", err)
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
	if agentChanged && notificationsChanged {
		subscriptions, err := r.setNotificationsWithRetry(ctx, remote.Name, config.Notifications)
		if err != nil {
			partial := *config
			partial.Notifications = previous.Notifications
			return nil, updatedPartially(&partial, "configuring notifications", err)
		}
		remote.Notifications = subscriptions
	} else if notificationsChanged {
		subscriptions, err := r.setNotifications(ctx, resources.ZeroOpsAgentNamePrefix+id, config.Notifications)
		if err != nil {
			return nil, fmt.Errorf("cannot update notifications: %w", err)
		}
		remote.Notifications = subscriptions
	}
	return &remote, nil
}

func (r *ResourceZeroOpsAgent) updateAgent(ctx context.Context, id string, config *resources.ZeroOpsAgentConfig, entry *PlanEntry) (*zeroops.ZeroOpsAgent, error) {
	paths := []string{"automatic_maintenance", "custom_instructions_path", "description", "display_name", "pause_status", "scope"}
	body := config.ZeroOpsAgent
	// The API rejects resending run_as.user_name when it differs from the caller,
	// so omit run_as from the update mask unless it changes.
	if entry.Changes.HasChange(zeroOpsRunAsPath) {
		paths = append(paths, "run_as")
	} else {
		body.RunAs = nil
	}

	return r.client.ZeroOps.UpdateZeroOpsAgent(ctx, zeroops.UpdateZeroOpsAgentRequest{
		Name:         resources.ZeroOpsAgentNamePrefix + id,
		UpdateMask:   fieldmask.FieldMask{Paths: paths},
		ZeroOpsAgent: body,
	})
}

// The engine does not retry partial failures. Retry only the subscription after the agent write succeeds.
func (r *ResourceZeroOpsAgent) setNotificationsWithRetry(ctx context.Context, agentName string, events []zeroops.EventSubscription) ([]zeroops.EventSubscription, error) {
	return retry.With(ctx, retry.IsTransient, func(context.Context) ([]zeroops.EventSubscription, error) {
		return r.setNotifications(ctx, agentName, events)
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
func (r *ResourceZeroOpsAgent) DoDelete(ctx context.Context, id string, state *resources.ZeroOpsAgentConfig) error {
	name := resources.ZeroOpsAgentNamePrefix + id
	// Keep the agent bound on permission errors only if a redeploy can restore saved receivers.
	hasNotifications := len(state.Notifications) > 0
	// Deleting an agent does not clear its notification subscription.
	if _, err := r.setNotifications(ctx, name, nil); err != nil {
		if !hasNotifications && errors.Is(err, apierr.ErrPermissionDenied) {
			return fmt.Errorf("cannot clear notifications: %w", err)
		}
		return zeroOpsNotificationError("clear", err)
	}
	err := r.client.ZeroOps.DeleteZeroOpsAgent(ctx, zeroops.DeleteZeroOpsAgentRequest{
		Name: name,
	})
	if hasNotifications && errors.Is(err, apierr.ErrPermissionDenied) {
		return fmt.Errorf("cannot delete agent after clearing notifications: %s", err.Error())
	}
	return err
}
