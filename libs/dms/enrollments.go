package dms

import (
	"context"
	"fmt"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

// FeatureRecordHistoryAuto is the enrollment under which deploys record deployment history
// without the bundle asking for it.
const FeatureRecordHistoryAuto = "record_history_auto"

// CheckEnrollments reports which of the given rollout features the workspace is enrolled in.
// The service leaves out a feature it does not know, so a missing key reads as not enrolled.
// Asking about no features is answered here: the service rejects an empty list.
// w must come from one of the CLI's client constructors (cmd/root or the bundle's
// Workspace.Client), which clear the "none" workspace_id: the generated method sends any
// non-empty WorkspaceID as X-Databricks-Workspace-Id.
func CheckEnrollments(ctx context.Context, w *databricks.WorkspaceClient, features ...string) (map[string]bool, error) {
	if len(features) == 0 {
		return map[string]bool{}, nil
	}
	resp, err := w.BundleDeployments.CheckEnrollments(ctx, bundledeployments.CheckEnrollmentsRequest{Features: features})
	if err != nil {
		return nil, fmt.Errorf("checking enrollments: %w", err)
	}
	return resp.Enrollments, nil
}
