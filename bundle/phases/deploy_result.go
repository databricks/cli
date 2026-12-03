package phases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/httpclient"
	coreapierr "github.com/databricks/sdk-go/core/apierr"
)

const (
	errorClassUser    = "USER"
	errorClassService = "SERVICE"
)

// deployResult is what a deploy reports in the result file. Fields that don't apply are left out.
type deployResult struct {
	// ErrorClass is set only when the deploy failed.
	ErrorClass string `json:"error_class,omitempty"`
}

// WriteDeployResultOnExit writes how the deploy ended to the file named by
// DATABRICKS_AUTO_DEPLOY_RESULT_FILE: {} on success, otherwise the failure's class. The caller defers
// it, so it also runs while a panic unwinds; it reports a panic as SERVICE, because a panic is a CLI
// bug rather than a problem with the bundle, and then re-panics. A missing file means the deploy
// never got far enough to write it. retErr points at the command's error.
func WriteDeployResultOnExit(ctx context.Context, retErr *error) {
	path, _ := env.AutoDeployResultFile(ctx)
	if r := recover(); r != nil {
		if path != "" {
			writeDeployResult(ctx, path, deployResult{ErrorClass: errorClassService})
		}
		panic(r)
	}
	if path == "" {
		return
	}

	var result deployResult
	switch {
	case logdiag.HasError(ctx):
		result.ErrorClass = deployErrorClass(logdiag.GetErrorCauses(ctx))
	case *retErr != nil:
		result.ErrorClass = deployErrorClass([]error{*retErr})
	}
	writeDeployResult(ctx, path, result)
}

func writeDeployResult(ctx context.Context, path string, result deployResult) {
	data, err := json.Marshal(result)
	if err == nil {
		err = atomicfile.Write(path, data, 0o644)
	}
	if err != nil {
		log.Warnf(ctx, "Failed to write the deploy result to %s", filepath.ToSlash(path))
		log.Debugf(ctx, "Deploy result write error: %s", err)
	}
}

// deployErrorClass classifies a failed deploy from its error causes. A follow-on error repeats a
// failure that is reported separately, so it is skipped. USER wins among the rest, so a service
// failure cannot mask an error the customer must fix. With no cause left, USER is the default.
func deployErrorClass(causes []error) string {
	found := false
	for _, cause := range expandCauses(causes) {
		if _, ok := errors.AsType[logdiag.FollowOnError](cause); ok {
			continue
		}
		found = true
		if errorClass(cause) == errorClassUser {
			return errorClassUser
		}
	}
	if !found {
		return errorClassUser
	}
	return errorClassService
}

// expandCauses replaces each CausesError with the causes it carries.
func expandCauses(causes []error) []error {
	var expanded []error
	for _, cause := range causes {
		if multi, ok := errors.AsType[logdiag.CausesError](cause); ok {
			expanded = append(expanded, expandCauses(multi.Causes)...)
			continue
		}
		expanded = append(expanded, cause)
	}
	return expanded
}

// errorClass reports SERVICE for API 5xx, 429 or 408 errors, SDK inactivity timeouts, and HTTP/2
// lost connections. Other errors are USER because a wrong host, proxy or certificate can cause
// network failures too. When in doubt it says USER, because the runner shows the customer the
// message of a USER failure and hides a SERVICE one. 501 is USER: the API is not enabled in the
// workspace, which the customer can act on.
func errorClass(err error) string {
	if retry.IsInactivityTimeout(err) || retry.IsConnectionLost(err) {
		return errorClassService
	}
	status, ok := apiStatus(err)
	if ok && (status == http.StatusRequestTimeout || status == http.StatusTooManyRequests ||
		(status >= http.StatusInternalServerError && status != http.StatusNotImplemented)) {
		return errorClassService
	}
	return errorClassUser
}

// apiStatus returns the HTTP status of an API or OAuth error.
func apiStatus(err error) (int, bool) {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode, true
	}
	if coreErr, ok := errors.AsType[*coreapierr.APIError](err); ok {
		return coreErr.HTTPStatusCode(), true
	}
	if httpErr, ok := errors.AsType[*httpclient.HttpError](err); ok {
		return httpErr.HTTPStatusCode(), true
	}
	// The SDK reports some OAuth token failures as these sentinels instead of an HTTP error.
	serviceStatuses := []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusGatewayTimeout}
	for _, status := range serviceStatuses {
		if sentinel, ok := apierr.ByStatusCode(status); ok && errors.Is(err, sentinel) {
			return status, true
		}
	}
	return 0, false
}
