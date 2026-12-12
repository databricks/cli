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
func CheckEnrollments(ctx context.Context, w *databricks.WorkspaceClient, features ...string) (map[string]bool, error) {
	if len(features) == 0 {
		return map[string]bool{}, nil
	}
	resp, err := w.BundleDeployments.CheckEnrollments(ctx, bundledeployments.CheckEnrollmentsRequest{Features: features})
	if err != nil {
		return nil, fmt.Errorf("checking enrollments: %w", err)
	}
	if resp.Enrollments == nil {
		return map[string]bool{}, nil
	}
	return resp.Enrollments, nil
}
