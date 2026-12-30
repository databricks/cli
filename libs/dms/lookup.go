package dms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

// FetchDeployment returns the deployment recorded under statePath and its id, the object id of
// the workspace node the service creates there. It returns an empty id and a nil deployment when
// there is no node yet.
//
// TODO: a deployment is only usable when both the node and the service's record exist, and a
// half-created one - node present, record missing - blocks the bundle at startup even though
// CreateDeployment already recovers from it. Return an empty id and version unless both halves
// are there, leaving the caller to call CreateDeployment to create or finalize it.
//
// TODO: ask the service for a lookup by state path, so this is one round trip rather than two - a
// workspace lookup to turn the node into an id, then a get by that id.
func FetchDeployment(ctx context.Context, w *databricks.WorkspaceClient, statePath string) (string, *bundledeployments.Deployment, error) {
	return FetchDeploymentWithPause(ctx, w, statePath, retry.DefaultInterval)
}

// FetchDeploymentWithPause is FetchDeployment with pause between the attempts of each read, for a
// caller whose failure only turns history off, such as BestEffortRetryPause's users.
func FetchDeploymentWithPause(ctx context.Context, w *databricks.WorkspaceClient, statePath string, pause time.Duration) (string, *bundledeployments.Deployment, error) {
	deploymentID, deployment, _, _, err := fetchDeployment(ctx, w, statePath, pause)
	return deploymentID, deployment, err
}

// GetDeploymentIDAtStatePath returns the deployment ID stored under statePath, or an empty ID if
// the deployment node does not exist. The error is the lookup's own, so a caller that retries it
// adds its context once, after the retries.
func GetDeploymentIDAtStatePath(ctx context.Context, w *databricks.WorkspaceClient, statePath string) (string, error) {
	obj, err := w.Workspace.GetStatusByPath(ctx, path.Join(statePath, DeploymentNodeName))
	if errors.Is(err, apierr.ErrNotFound) || errors.Is(err, apierr.ErrResourceDoesNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(obj.ObjectId, 10), nil
}

// FetchDeploymentWithSiblingTargets is FetchDeployment that also returns the deployment's sibling
// targets, from the same response, and whether they were read. A list that doesn't decode is
// reported as not read rather than failing the read of the deployment.
func FetchDeploymentWithSiblingTargets(ctx context.Context, w *databricks.WorkspaceClient, statePath string) (string, *bundledeployments.Deployment, []SiblingTarget, bool, error) {
	return fetchDeployment(ctx, w, statePath, retry.DefaultInterval)
}

// fetchDeployment is the one read of the deployment record. It is a raw GET rather than the SDK's
// GetDeployment because the SDK's Deployment does not carry sibling_targets yet.
//
// TODO: switch to the SDK's GetDeployment once its Deployment has sibling_targets.
func fetchDeployment(ctx context.Context, w *databricks.WorkspaceClient, statePath string, pause time.Duration) (string, *bundledeployments.Deployment, []SiblingTarget, bool, error) {
	deploymentID, err := retry.WithPause(ctx, pause, retry.IsTransientRead, func(ctx context.Context) (string, error) {
		return GetDeploymentIDAtStatePath(ctx, w, statePath)
	})
	if err != nil {
		return "", nil, nil, false, fmt.Errorf("looking up deployment at %s: %w", path.Join(statePath, DeploymentNodeName), err)
	}
	if deploymentID == "" {
		return "", nil, nil, true, nil
	}

	client, err := databricksclient.New(w.Config)
	if err != nil {
		return "", nil, nil, false, err
	}
	response, err := retry.WithPause(ctx, pause, retry.IsTransientRead, func(ctx context.Context) (*deploymentWithSiblingTargets, error) {
		var response deploymentWithSiblingTargets
		err := client.Do(ctx, http.MethodGet, deploymentPath(deploymentID), auth.WorkspaceIDHeaders(client.Config), nil, nil, &response)
		if err != nil {
			return nil, err
		}
		return &response, nil
	})
	if err != nil {
		return "", nil, nil, false, err
	}
	if response.SiblingTargetsErr != nil {
		log.Debugf(ctx, "Could not read the sibling targets of deployment %s: %s", deploymentID, response.SiblingTargetsErr)
		return deploymentID, &response.Deployment, nil, false, nil //nolint:nilerr // reported as not read, so the deploy keeps the stored list
	}
	return deploymentID, &response.Deployment, response.SiblingTargets, true, nil
}

type deploymentWithSiblingTargets struct {
	Deployment     bundledeployments.Deployment
	SiblingTargets []SiblingTarget

	// SiblingTargetsErr is why sibling_targets didn't decode. The targets are only links for the
	// Deployments UI, so this doesn't fail the decode: every DMS-only command reads the deployment at
	// startup, and a list in an unexpected shape must not stop them.
	SiblingTargetsErr error
}

func (d *deploymentWithSiblingTargets) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &d.Deployment); err != nil {
		return err
	}
	var siblingTargets siblingTargetsBody
	if err := json.Unmarshal(data, &siblingTargets); err != nil {
		d.SiblingTargetsErr = err
		return nil //nolint:nilerr // kept in SiblingTargetsErr so the rest of the deployment still decodes
	}
	d.SiblingTargets = siblingTargets.SiblingTargets
	return nil
}
