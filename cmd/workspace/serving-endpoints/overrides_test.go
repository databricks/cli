package serving_endpoints

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

func entity(name string, deployment serving.ServedModelStateDeployment, msg string) serving.ServedEntityOutput {
	return serving.ServedEntityOutput{
		Name:  name,
		State: &serving.ServedModelState{Deployment: deployment, DeploymentStateMessage: msg},
	}
}

func TestEndpointProgressMessage(t *testing.T) {
	inProgress := &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}

	tests := []struct {
		name     string
		endpoint *serving.ServingEndpointDetailed
		want     string
	}{
		{
			name: "pending config entity message",
			endpoint: &serving.ServingEndpointDetailed{
				State: inProgress,
				PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{
					entity("iris-1", serving.ServedModelStateDeploymentDeploymentCreating, "Container image creation in progress"),
				}},
			},
			want: "iris-1: Container image creation in progress",
		},
		{
			name: "multiple entities, deployment state when message is empty",
			endpoint: &serving.ServingEndpointDetailed{
				State: inProgress,
				PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{
					entity("a-1", serving.ServedModelStateDeploymentDeploymentCreating, "Provisioning"),
					entity("b-2", serving.ServedModelStateDeploymentDeploymentReady, ""),
				}},
			},
			want: "a-1: Provisioning; b-2: DEPLOYMENT_READY",
		},
		{
			name: "falls back to active config when nothing is pending",
			endpoint: &serving.ServingEndpointDetailed{
				State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating},
				Config: &serving.EndpointCoreConfigOutput{ServedEntities: []serving.ServedEntityOutput{
					entity("iris-1", serving.ServedModelStateDeploymentDeploymentReady, "Served entity creation succeeded"),
				}},
			},
			want: "iris-1: Served entity creation succeeded",
		},
		{
			name: "no entity state keeps the old message",
			endpoint: &serving.ServingEndpointDetailed{
				State:         inProgress,
				PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{{Name: "iris-1"}}},
			},
			want: "current status: IN_PROGRESS",
		},
		{
			name: "active config is not shown while an update is in progress",
			endpoint: &serving.ServingEndpointDetailed{
				State: inProgress,
				Config: &serving.EndpointCoreConfigOutput{ServedEntities: []serving.ServedEntityOutput{
					entity("iris-1", serving.ServedModelStateDeploymentDeploymentReady, "Served entity creation succeeded"),
				}},
			},
			want: "current status: IN_PROGRESS",
		},
		{
			name:     "no state at all",
			endpoint: &serving.ServingEndpointDetailed{},
			want:     "current status: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, endpointProgressMessage(tt.endpoint))
		})
	}
}

func TestWaitProgressPrintsChangesWithoutTTY(t *testing.T) {
	// SetupTest without prompt support is the agent/CI case: no spinner renders.
	ctx, tst := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	defer tst.Done()

	var stderr bytes.Buffer
	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(&stderr, tst.Stderr)
		close(copied)
	}()

	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	p := newWaitProgress(ctx)
	p.start = start
	p.now = func() time.Time { return start.Add(90 * time.Second) }
	for _, msg := range []string{"Container image creation pending", "Container image creation pending", "Provisioning"} {
		p.report(ctx, &serving.ServingEndpointDetailed{
			PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{
				entity("iris-1", serving.ServedModelStateDeploymentDeploymentCreating, msg),
			}},
		})
	}
	p.report(ctx, &serving.ServingEndpointDetailed{
		State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating},
		Config: &serving.EndpointCoreConfigOutput{ServedEntities: []serving.ServedEntityOutput{
			entity("iris-1", serving.ServedModelStateDeploymentDeploymentReady, "Served entity creation succeeded"),
		}},
	})
	p.close()
	tst.Done()
	<-copied

	assert.Equal(t, "iris-1: Container image creation pending (1m30s)\niris-1: Provisioning (1m30s)\n", stderr.String())
}

func TestWaitProgressExplain(t *testing.T) {
	waitErr := errors.New("failed to reach NOT_UPDATING, got UPDATE_FAILED: current status: UPDATE_FAILED")
	halted := retries.Halt(waitErr)
	cmd := &cobra.Command{Use: "update-config"}

	t.Run("adds entity state and log commands", func(t *testing.T) {
		// Shape of a real endpoint whose container build failed.
		p := &waitProgress{endpoint: &serving.ServingEndpointDetailed{
			Name:  "my-endpoint",
			State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed},
			PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{
				entity("bad_model-1", serving.ServedModelStateDeploymentDeploymentFailed,
					"Container build failed. Cause: user_pip_resolution. See Build Logs for details."),
			}},
		}}
		err := p.explain(cmd, "my-endpoint", halted)
		assert.ErrorIs(t, err, halted)
		assert.Equal(t, halted.Error()+`
bad_model-1: Container build failed. Cause: user_pip_resolution. See Build Logs for details.
  build logs:  databricks serving-endpoints build-logs my-endpoint bad_model-1
  server logs: databricks serving-endpoints logs my-endpoint bad_model-1`, err.Error())
	})

	t.Run("profile flag is carried into the suggested commands", func(t *testing.T) {
		withProfile := &cobra.Command{Use: "update-config"}
		withProfile.Flags().String("profile", "", "")
		assert.NoError(t, withProfile.Flags().Set("profile", "staging"))
		p := &waitProgress{endpoint: &serving.ServingEndpointDetailed{
			State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed},
			PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{
				entity("m-1", serving.ServedModelStateDeploymentDeploymentFailed, "boom"),
			}},
		}}
		err := p.explain(withProfile, "ep", halted)
		assert.Contains(t, err.Error(), "build-logs ep m-1 --profile staging")
		assert.Contains(t, err.Error(), "logs ep m-1 --profile staging")
	})

	t.Run("timeout is explained", func(t *testing.T) {
		p := &waitProgress{endpoint: &serving.ServingEndpointDetailed{
			PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{
				entity("m-1", serving.ServedModelStateDeploymentDeploymentCreating, "Provisioning"),
			}},
		}}
		timedOut := &retries.ErrTimedOut{}
		assert.Contains(t, p.explain(cmd, "ep", timedOut).Error(), "m-1: Provisioning")
	})

	t.Run("API error from a failed poll is returned unchanged", func(t *testing.T) {
		// The last successful poll is stale once a GET fails, so it must not be shown.
		p := &waitProgress{endpoint: &serving.ServingEndpointDetailed{
			PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{
				entity("m-1", serving.ServedModelStateDeploymentDeploymentCreating, "Provisioning"),
			}},
		}}
		apiErr := &apierr.APIError{StatusCode: 404, Message: "not found"}
		err := p.explain(cmd, "ep", retries.Halt(apiErr))
		assert.Equal(t, retries.Halt(apiErr), err)
	})

	t.Run("no poll result keeps the error", func(t *testing.T) {
		p := &waitProgress{}
		assert.Equal(t, halted, p.explain(cmd, "my-endpoint", halted))
	})

	t.Run("entities without state keep the error", func(t *testing.T) {
		p := &waitProgress{endpoint: &serving.ServingEndpointDetailed{
			PendingConfig: &serving.EndpointPendingConfig{ServedEntities: []serving.ServedEntityOutput{{Name: "m-1"}}},
		}}
		assert.Equal(t, halted, p.explain(cmd, "my-endpoint", halted))
	})

	t.Run("active config is not shown for a failed update", func(t *testing.T) {
		// Without a pending config, the active config's old state must not be
		// presented as the state of the update that failed.
		p := &waitProgress{endpoint: &serving.ServingEndpointDetailed{
			State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed},
			Config: &serving.EndpointCoreConfigOutput{ServedEntities: []serving.ServedEntityOutput{
				entity("iris-1", serving.ServedModelStateDeploymentDeploymentReady, "Served entity creation succeeded"),
			}},
		}}
		assert.Equal(t, halted, p.explain(cmd, "ep", halted))
	})
}

func TestIsWaitFailure(t *testing.T) {
	failed := &serving.ServingEndpointDetailed{State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}}
	canceled := &serving.ServingEndpointDetailed{State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateUpdateCanceled}}
	inProgress := &serving.ServingEndpointDetailed{State: &serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}}
	halted := retries.Halt(errors.New("failed to reach NOT_UPDATING, got UPDATE_FAILED"))

	assert.True(t, isWaitFailure(halted, failed))
	assert.True(t, isWaitFailure(halted, canceled))
	assert.True(t, isWaitFailure(fmt.Errorf("wrapped: %w", &retries.ErrTimedOut{}), inProgress))
	assert.True(t, isWaitFailure(&retries.ErrTimedOut{}, nil))

	// A poll that failed for another reason halts the wait too; the last poll was
	// not a failed update, so its entities are not the cause.
	assert.False(t, isWaitFailure(retries.Halt(&apierr.APIError{StatusCode: 404}), inProgress))
	assert.False(t, isWaitFailure(retries.Halt(&url.Error{Op: "Get", URL: "https://example", Err: errors.New("connection reset")}), inProgress))
	assert.False(t, isWaitFailure(retries.Halt(context.Canceled), inProgress))
	assert.False(t, isWaitFailure(halted, nil))
}
