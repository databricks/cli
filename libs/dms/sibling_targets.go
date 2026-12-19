package dms

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
)

// MaxSiblingTargets is the most sibling targets the service stores on a deployment.
const MaxSiblingTargets = 20

// SiblingTarget is another target of the bundle, which the Deployments UI links to from a
// deployment. A target in the same workspace carries its deployment's ID; one in another
// workspace carries the host and workspace ID to link to instead.
type SiblingTarget struct {
	TargetName    string `json:"target_name"`
	WorkspaceHost string `json:"workspace_host,omitempty"`
	WorkspaceID   int64  `json:"workspace_id,omitempty"`
	DeploymentID  string `json:"deployment_id,omitempty"`
}

// SiblingLookup is what a deploy found out about one other target of the bundle.
type SiblingLookup struct {
	Target SiblingTarget

	// Unknown is set when the lookup could not tell whether the target is deployed, for
	// example because it was denied or timed out. The entry the service holds for the
	// target, if any, is kept rather than dropped.
	Unknown bool
}

// siblingTargetsBody is the deployment as far as sibling targets go: the field is not in the
// SDK yet, so it is read and written on its own.
//
// TODO: switch to the SDK's generated fields once the SDK has them.
type siblingTargetsBody struct {
	SiblingTargets []SiblingTarget `json:"sibling_targets"`
}

func deploymentPath(deploymentID string) string {
	return "/api/2.0/bundle/" + DeploymentName(deploymentID)
}

// GetSiblingTargets returns the sibling targets the service holds for the deployment.
func GetSiblingTargets(ctx context.Context, w *databricks.WorkspaceClient, deploymentID string) ([]SiblingTarget, error) {
	client, err := databricksclient.New(w.Config)
	if err != nil {
		return nil, err
	}
	var resp siblingTargetsBody
	err = client.Do(ctx, http.MethodGet, deploymentPath(deploymentID), auth.WorkspaceIDHeaders(client.Config), nil, nil, &resp)
	if err != nil {
		return nil, err
	}
	return resp.SiblingTargets, nil
}

// UpdateSiblingTargets replaces the sibling targets the service holds for the deployment. It
// is its own request because the service rejects a whole update whose mask names a path it
// does not know, so adding the path to the metadata update would fail that update too.
func UpdateSiblingTargets(ctx context.Context, w *databricks.WorkspaceClient, deploymentID string, targets []SiblingTarget) error {
	client, err := databricksclient.New(w.Config)
	if err != nil {
		return err
	}
	// An empty list is how the stored list is cleared, so it is sent rather than left out.
	body := siblingTargetsBody{SiblingTargets: targets}
	if body.SiblingTargets == nil {
		body.SiblingTargets = []SiblingTarget{}
	}
	query := map[string]any{"update_mask": "sibling_targets"}
	return client.Do(ctx, http.MethodPatch, deploymentPath(deploymentID), auth.WorkspaceIDHeaders(client.Config), query, body, nil)
}

// MergeSiblingTargets returns the sibling targets to store, sorted by name: each target a
// lookup found, and for each target it could not tell about, the entry stored holds for it.
func MergeSiblingTargets(stored []SiblingTarget, lookups []SiblingLookup) []SiblingTarget {
	var result []SiblingTarget
	for _, l := range lookups {
		if !l.Unknown {
			result = append(result, l.Target)
			continue
		}
		i := slices.IndexFunc(stored, func(s SiblingTarget) bool { return s.TargetName == l.Target.TargetName })
		if i >= 0 {
			result = append(result, stored[i])
		}
	}
	slices.SortFunc(result, func(a, b SiblingTarget) int { return strings.Compare(a.TargetName, b.TargetName) })
	return result
}
