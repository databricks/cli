package dms

import (
	"context"
	"fmt"
	"net/http"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/databricks-sdk-go"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

// FeatureRecordHistoryAuto is the enrollment under which deploys record deployment history
// without the bundle asking for it.
const FeatureRecordHistoryAuto = "record_history_auto"

const checkEnrollmentsPath = "/api/2.0/bundle/enrollments:check"

// CheckEnrollments reports which of the given rollout features the workspace is enrolled in.
// The service leaves out a feature it does not know, so a missing key reads as not enrolled.
// Asking about no features is answered here: the service rejects an empty list.
func CheckEnrollments(ctx context.Context, w *databricks.WorkspaceClient, features ...string) (map[string]bool, error) {
	if len(features) == 0 {
		return map[string]bool{}, nil
	}
	resp, err := checkEnrollments(ctx, w, bundledeployments.CheckEnrollmentsRequest{Features: features})
	if err != nil {
		return nil, fmt.Errorf("checking enrollments: %w", err)
	}
	return resp.Enrollments, nil
}

func checkEnrollments(ctx context.Context, w *databricks.WorkspaceClient, req bundledeployments.CheckEnrollmentsRequest) (*bundledeployments.CheckEnrollmentsResponse, error) {
	if w.Config.WorkspaceID != profile.WorkspaceIDNone {
		return w.BundleDeployments.CheckEnrollments(ctx, req)
	}
	// The generated method sends any non-empty WorkspaceID as X-Databricks-Workspace-Id, so it
	// would send the CLI-only "none" sentinel as a routing identifier. The SDK has no per-call
	// way to leave the header out, and the client's config is shared and must not be copied,
	// so this case makes the same call with the CLI's own workspace headers.
	client, err := databricksclient.New(w.Config)
	if err != nil {
		return nil, err
	}
	var resp bundledeployments.CheckEnrollmentsResponse
	err = client.Do(ctx, http.MethodGet, checkEnrollmentsPath, auth.WorkspaceIDHeaders(client.Config), nil, req, &resp)
	return &resp, err
}
