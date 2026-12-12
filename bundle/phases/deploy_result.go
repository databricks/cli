package phases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/httpclient"
	coreapierr "github.com/databricks/sdk-go/core/apierr"
)

const (
	errorClassUser    = "USER"
	errorClassService = "SERVICE"
)

// deployResult is what a deploy reports in the result file. Fields that don't apply are left out.
// ErrorCode is the server error code, or the CLI diagnostic ID, of the cause that decided ErrorClass.
type deployResult struct {
	DeploymentID string `json:"deployment_id,omitempty"`
	// Set when the run created a version, including one recovered after a lost CreateVersion
	// response. A missing field does not mean no version was created.
	VersionName string `json:"version_name,omitempty"`
	ErrorClass  string `json:"error_class,omitempty"`
	ErrorCode   string `json:"error_code,omitempty"`
}

// WriteDeployResultOnExit writes the known deployment and created version, and the failure's class
// and code, to DATABRICKS_AUTO_DEPLOY_RESULT_FILE. The caller defers it, so it also runs while a
// panic unwinds; it reports a panic as SERVICE, because a panic is a CLI bug rather than a problem
// with the bundle, and then re-panics. A missing file means the CLI did not reach this writer or
// could not write the file (for example a flag error, a killed process, a direct-engine worker
// panic, or an unwritable path), so the runner should treat a failed exit with no file as unknown.
// retErr points at the command's error. Cancellation at the approval prompt has no error class
// because it returns without error; non-interactive runners cannot reach it.
func WriteDeployResultOnExit(ctx context.Context, b **bundle.Bundle, retErr *error) {
	r := recover()
	path, _ := env.AutoDeployResultFile(ctx)
	var result deployResult
	if *b != nil {
		db := &(*b).DeploymentBundle
		result.DeploymentID = db.StateDB.DeploymentID
		if db.CreatedVersionID != 0 {
			result.VersionName = dms.VersionName(result.DeploymentID, db.CreatedVersionID)
		}
	}
	if r != nil {
		if path != "" {
			result.ErrorClass = errorClassService
			writeDeployResult(ctx, path, result)
		}
		panic(r)
	}
	if path == "" {
		return
	}

	switch {
	case logdiag.HasError(ctx):
		result.ErrorClass, result.ErrorCode = classifyDeploy(logdiag.GetErrorCauses(ctx), logdiag.GetErrorIDs(ctx))
	case *retErr != nil:
		// A returned error has no diagnostic, so it has no ID.
		result.ErrorClass, result.ErrorCode = classifyDeploy([]error{*retErr}, []diag.ID{""})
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

// classifyDeploy classifies a failed deploy from its error causes and returns the class with the
// code of the cause that decided it. ids[i] is the ID of causes[i]. A follow-on error repeats a
// failure that is reported separately, so it is skipped. USER wins among the rest, so a service
// failure cannot mask an error the customer must fix. With no cause left, USER is the default and
// has no code.
func classifyDeploy(causes []error, ids []diag.ID) (string, string) {
	found := false
	var serviceCode string
	for i, cause := range causes {
		for _, c := range expandCauses([]error{cause}) {
			if _, ok := errors.AsType[logdiag.FollowOnError](c); ok {
				continue
			}
			code := errorCode(c, ids[i])
			if errorClass(c) == errorClassUser {
				return errorClassUser, code
			}
			if !found {
				found = true
				serviceCode = code
			}
		}
	}
	if !found {
		return errorClassUser, ""
	}
	return errorClassService, serviceCode
}

// errorCode returns the server error code of an API error, or else the ID of the diagnostic that
// logged the cause. A UserError's wrapped API code describes the request, not the customer's
// mistake, so it is skipped.
func errorCode(err error, id diag.ID) string {
	if _, ok := errors.AsType[logdiag.UserError](err); ok {
		return string(id)
	}
	if code := apiErrorCode(err); code != "" {
		return code
	}
	return string(id)
}

// apiErrorCode returns the error code of a classic or core API error, or "" if it has none.
// Core API errors carry the code only in the HTTP body.
func apiErrorCode(err error) string {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.ErrorCode
	}
	if coreErr, ok := errors.AsType[*coreapierr.APIError](err); ok {
		return sdkgo.APIErrorCode(coreErr)
	}
	return ""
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

// errorClass reports SERVICE for API 5xx, 499, 429 or 408 errors, the canceled sentinel from the
// OAuth token endpoint, SDK inactivity timeouts, specific HTTP/2 and transport failures, and
// unexpected EOF while reading a response body (not while decoding local input). Other errors are
// USER because a wrong host, proxy or certificate can cause network
// failures too. When in doubt it says USER, because the runner shows the customer the
// message of a USER failure and hides a SERVICE one. 501 is USER: the API is not enabled in the
// workspace, which the customer can act on. A logdiag.UserError is USER too.
// REQUEST_LIMIT_EXCEEDED at 429 is USER because the customer must address the quota.
func errorClass(err error) string {
	if err == nil {
		return errorClassUser
	}
	if _, ok := errors.AsType[logdiag.UserError](err); ok {
		return errorClassUser
	}
	status, ok := apiStatus(err)
	if ok {
		if status == http.StatusTooManyRequests && apiErrorCode(err) == "REQUEST_LIMIT_EXCEEDED" {
			return errorClassUser
		}
		if status == retry.StatusCanceled || retry.IsServiceStatus(status) {
			return errorClassService
		}
		return errorClassUser
	}
	_, cutBody := errors.AsType[retry.CutBodyError](err)
	// The OAuth token client reports a 499 as this sentinel without an APIError.
	if cutBody || errors.Is(err, apierr.ErrCancelled) || retry.IsResponseBodyEOF(err) || retry.IsInactivityTimeout(err) ||
		retry.IsConnectionLost(err) || httptransport.IsStreamError(err) || retry.IsTransientReadTransport(err) {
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
	return retry.OAuthTokenStatus(err)
}
