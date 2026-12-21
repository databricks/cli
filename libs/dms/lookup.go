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
	deploymentID, err := retry.WithPause(ctx, pause, retry.IsTransientRead, func(ctx context.Context) (string, error) {
		return GetDeploymentIDAtStatePath(ctx, w, statePath)
	})
	if err != nil || deploymentID == "" {
		return "", nil, err
	}
	deployment, err := retry.WithPause(ctx, pause, retry.IsTransientRead, func(ctx context.Context) (*bundledeployments.Deployment, error) {
		return w.BundleDeployments.GetDeployment(ctx, bundledeployments.GetDeploymentRequest{
			Name: DeploymentName(deploymentID),
		})
	})
	if err != nil {
		return "", nil, err
	}
	return deploymentID, deployment, nil
}

// GetDeploymentIDAtStatePath returns the deployment ID stored under statePath, or an empty ID if
// the deployment node does not exist.
func GetDeploymentIDAtStatePath(ctx context.Context, w *databricks.WorkspaceClient, statePath string) (string, error) {
	nodePath := path.Join(statePath, DeploymentNodeName)
	obj, err := w.Workspace.GetStatusByPath(ctx, nodePath)
	if errors.Is(err, apierr.ErrNotFound) || errors.Is(err, apierr.ErrResourceDoesNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("looking up deployment at %s: %w", nodePath, err)
	}
	return strconv.FormatInt(obj.ObjectId, 10), nil
}

// FetchDeploymentWithSiblingTargets reads deployment metadata and the sibling targets from the same
// response, so recording them does not need a second GET for the deployment.
func FetchDeploymentWithSiblingTargets(ctx context.Context, w *databricks.WorkspaceClient, statePath string) (string, *bundledeployments.Deployment, []SiblingTarget, error) {
	deploymentID, err := retry.WithPause(ctx, retry.DefaultInterval, retry.IsTransientRead, func(ctx context.Context) (string, error) {
		return GetDeploymentIDAtStatePath(ctx, w, statePath)
	})
	if err != nil || deploymentID == "" {
		return deploymentID, nil, []SiblingTarget{}, err
	}

	client, err := databricksclient.New(w.Config)
	if err != nil {
		return "", nil, nil, err
	}
	response, err := retry.WithPause(ctx, retry.DefaultInterval, retry.IsTransientRead, func(ctx context.Context) (*deploymentWithSiblingTargets, error) {
		var response deploymentWithSiblingTargets
		err := client.Do(ctx, http.MethodGet, deploymentPath(deploymentID), auth.WorkspaceIDHeaders(client.Config), nil, nil, &response)
		if err != nil {
			return nil, err
		}
		return &response, nil
	})
	if err != nil {
		return "", nil, nil, err
	}
	return deploymentID, &response.Deployment, response.SiblingTargets, nil
}

type deploymentWithSiblingTargets struct {
	Deployment     bundledeployments.Deployment
	SiblingTargets []SiblingTarget
}

func (d *deploymentWithSiblingTargets) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &d.Deployment); err != nil {
		return err
	}
	var siblingTargets siblingTargetsBody
	if err := json.Unmarshal(data, &siblingTargets); err != nil {
		return err
	}
	d.SiblingTargets = siblingTargets.SiblingTargets
	if d.SiblingTargets == nil {
		d.SiblingTargets = []SiblingTarget{}
	}
	return nil
}
