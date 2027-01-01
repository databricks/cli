package appdeploy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	sdkapps "github.com/databricks/databricks-sdk-go/service/apps"
)

// StartTimeout matches the SDK's default wait for Apps.Start.
const StartTimeout = 20 * time.Minute

// StopTimeout matches the SDK's default wait for Apps.Stop.
const StopTimeout = 20 * time.Minute

// UpdateTimeout matches the SDK's default wait for Apps.CreateUpdate.
const UpdateTimeout = 20 * time.Minute

// deploymentTimeout matches the SDK's default wait for Apps.Deploy.
const deploymentTimeout = 20 * time.Minute

// The waits below poll again after a transient read error, unlike the SDK waiters; see retry.Wait.

// WaitActive waits for the app compute to become active, calling onProgress (if set) on every poll.
func WaitActive(ctx context.Context, w *databricks.WorkspaceClient, appName string, onProgress func(*sdkapps.App)) (*sdkapps.App, error) {
	return retry.Wait(ctx, StartTimeout, "app "+appName, retry.SDKPoll(func(timeout time.Duration, callback func(*sdkapps.App)) (*sdkapps.App, error) {
		return w.Apps.WaitGetAppActive(ctx, appName, timeout, callback)
	}), onProgress)
}

// WaitStopped waits up to timeout for the stop that wait tracks, calling onProgress (if set) on every poll.
func WaitStopped(ctx context.Context, wait *sdkapps.WaitGetAppStopped[sdkapps.App], timeout time.Duration, onProgress func(*sdkapps.App)) (*sdkapps.App, error) {
	return retry.Wait(ctx, timeout, "app "+wait.Name, retry.SDKPoll(wait.Poll), onProgress)
}

func logProgress(ctx context.Context, msg string) {
	if msg == "" {
		return
	}
	cmdio.LogString(ctx, "✓ "+msg)
}

// BuildDeployment constructs an AppDeployment from the app's source code path, inline config and git source.
func BuildDeployment(sourcePath string, config *resources.AppConfig, gitSource *sdkapps.GitSource) sdkapps.AppDeployment {
	// GitRepository is not supported in the Deploy API, only as part of Create, so we need to remove it.
	if gitSource != nil {
		gitSource.GitRepository = nil
	}
	deployment := sdkapps.AppDeployment{
		Mode:           sdkapps.AppDeploymentModeSnapshot,
		SourceCodePath: sourcePath,
		GitSource:      gitSource,
	}

	if config != nil {
		if len(config.Command) > 0 {
			deployment.Command = config.Command
		}

		if len(config.Env) > 0 {
			deployment.EnvVars = make([]sdkapps.EnvVar, len(config.Env))
			for i, env := range config.Env {
				deployment.EnvVars[i] = sdkapps.EnvVar{
					Name:      env.Name,
					Value:     env.Value,
					ValueFrom: env.ValueFrom,
				}
			}
		}
	}

	return deployment
}

// WaitForDeploymentToComplete waits for active and pending deployments on an app to finish.
// A deployment that ends in FAILED does not stop the caller: every caller deploys next,
// and the new deployment replaces the failed one. Starting an app whose source_code_path
// was set at Create triggers such a deployment, built from the app.yaml in the source
// rather than from the bundle's inline config.
func WaitForDeploymentToComplete(ctx context.Context, w *databricks.WorkspaceClient, app *sdkapps.App) error {
	if isInProgress(app.ActiveDeployment) {
		logProgress(ctx, "Waiting for the active deployment to complete...")
		succeeded, err := waitForDeployment(ctx, w, app.Name, app.ActiveDeployment.DeploymentId)
		if err != nil {
			return err
		}
		if succeeded {
			logProgress(ctx, "Active deployment is completed!")
		}
	}

	if isInProgress(app.PendingDeployment) {
		logProgress(ctx, "Waiting for the pending deployment to complete...")
		succeeded, err := waitForDeployment(ctx, w, app.Name, app.PendingDeployment.DeploymentId)
		if err != nil {
			return err
		}
		if succeeded {
			logProgress(ctx, "Pending deployment is completed!")
		}
	}

	return nil
}

func isInProgress(d *sdkapps.AppDeployment) bool {
	return d != nil && d.Status != nil && d.Status.State == sdkapps.AppDeploymentStateInProgress
}

// waitForDeployment reports whether the deployment succeeded. A FAILED deployment is
// not an error, see WaitForDeploymentToComplete.
func waitForDeployment(ctx context.Context, w *databricks.WorkspaceClient, appName, deploymentID string) (bool, error) {
	var last *sdkapps.AppDeployment
	_, err := retry.Wait(ctx, deploymentTimeout, "deployment "+deploymentID, retry.SDKPoll(func(timeout time.Duration, callback func(*sdkapps.AppDeployment)) (*sdkapps.AppDeployment, error) {
		return w.Apps.WaitGetDeploymentAppSucceeded(ctx, appName, deploymentID, timeout, callback)
	}), func(d *sdkapps.AppDeployment) {
		last = d
	})
	if err != nil && last != nil && last.Status != nil && last.Status.State == sdkapps.AppDeploymentStateFailed {
		cmdio.LogString(ctx, fmt.Sprintf("Deployment %s failed (%s), deploying again", deploymentID, last.Status.Message))
		return false, nil
	}
	return err == nil, err
}

// Start starts the app compute and waits for it to become active. onProgress, if not nil, is
// called on every poll while waiting.
//
// A start of an app whose compute is not STOPPED is rejected with 400 BAD_REQUEST ("Cannot start
// app X as its compute is in ACTIVE state"). That happens when the caller's view of the compute
// is stale: a retried deploy after the first start went through, or another client starting the
// app concurrently. On such a rejection the app is read once: an ACTIVE compute is returned as is,
// a STARTING one is waited for, and any other state keeps the original error.
func Start(ctx context.Context, w *databricks.WorkspaceClient, appName string, onProgress func(*sdkapps.App)) (*sdkapps.App, error) {
	wait, err := w.Apps.Start(ctx, sdkapps.StartAppRequest{Name: appName})
	if err == nil {
		return retry.Wait(ctx, StartTimeout, "app "+appName, retry.SDKPoll(wait.Poll), onProgress)
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok || apiErr.StatusCode != http.StatusBadRequest {
		return nil, err
	}
	app, getErr := w.Apps.GetByName(ctx, appName)
	if getErr != nil {
		// Wrap only getErr so that callers that retry transient errors see it: a failed read
		// leaves the compute state unknown, and the 400 alone would make the failure permanent.
		return nil, fmt.Errorf("reading app after start was rejected (%s): %w", err.Error(), getErr)
	}
	if app.ComputeStatus == nil {
		return nil, err
	}
	switch app.ComputeStatus.State {
	case sdkapps.ComputeStateActive:
		log.Debugf(ctx, "app %s compute is already active, ignoring start error: %s", appName, err)
		return app, nil
	case sdkapps.ComputeStateStarting:
		log.Debugf(ctx, "app %s compute is already starting, waiting for it instead: %s", appName, err)
		return WaitActive(ctx, w, appName, onProgress)
	default:
		return nil, err
	}
}

// isConfirmedRejection reports whether the deployment request that failed with err, sent with ctx
// from httptransport.WithWriteTracking, was rejected without being applied: the API answered with
// a 4xx other than those that leave it unknown (see httptransport.IsUncertainWrite), and no
// attempt the SDK made of it on its own may have been applied.
func isConfirmedRejection(ctx context.Context, err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok || apiErr.StatusCode < 400 || apiErr.StatusCode >= 500 {
		return false
	}
	return !httptransport.IsUncertainWrite(ctx, err) && !httptransport.WriteMayHaveApplied(ctx)
}

// Deploy deploys the app using the provided deployment request.
//
// Only a confirmed rejection (see isConfirmedRejection) is repeated. After one, for example because
// another deployment is in progress, Deploy waits for the app's deployments to complete and sends
// the request once more, and a caller may repeat Deploy after the second rejection, as
// bundle/direct does once a starting compute has settled. Any other error, including a response the SDK cannot parse and a failed wait for the
// deployment, is marked retry.NotRepeatable, because the request may have started a deployment
// and sending it again would start another one.
//
// The SDK repeats the request on its own, without telling the caller, after a 429 or 503, after a
// 4xx or 5xx whose message it takes for transient (such as "deadline exceeded" or "Timed out
// after"), and after a connection error containing "connection reset by peer", "connection
// refused", "TLS handshake timeout" or "i/o timeout". Of those, only a 429 and a failed dial say
// the attempt was not applied. When the SDK's repeat fails, the write tracking on ctx tells
// Deploy that an earlier attempt may have been applied, so the failure is not a confirmed
// rejection. Only a client built with httptransport.RetryReads, as bundle clients are, records
// the attempts; with another client such a rejection counts as confirmed. When it succeeds, Deploy waits for the deployment it started; an earlier attempt that
// was applied too would have started a deployment of the same source.
func Deploy(ctx context.Context, w *databricks.WorkspaceClient, appName string, deployment sdkapps.AppDeployment) error {
	ctx = httptransport.WithWriteTracking(ctx)
	wait, err := w.Apps.Deploy(ctx, sdkapps.CreateAppDeploymentRequest{
		AppName:       appName,
		AppDeployment: deployment,
	})
	if err != nil {
		if !isConfirmedRejection(ctx, err) {
			return retry.NotRepeatable(err)
		}
		existingApp, getErr := w.Apps.Get(ctx, sdkapps.GetAppRequest{Name: appName})
		if getErr != nil {
			return fmt.Errorf("failed to get app %s: %w", appName, getErr)
		}

		if waitErr := WaitForDeploymentToComplete(ctx, w, existingApp); waitErr != nil {
			return waitErr
		}

		wait, err = w.Apps.Deploy(ctx, sdkapps.CreateAppDeploymentRequest{
			AppName:       appName,
			AppDeployment: deployment,
		})
		if err != nil {
			if !isConfirmedRejection(ctx, err) {
				return retry.NotRepeatable(err)
			}
			return err
		}
	}

	_, err = retry.Wait(ctx, deploymentTimeout, "deployment "+wait.DeploymentId, retry.SDKPoll(wait.Poll), func(ad *sdkapps.AppDeployment) {
		if ad.Status == nil {
			return
		}
		logProgress(ctx, ad.Status.Message)
	})
	return retry.NotRepeatable(err)
}
