package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
)

// registerModelPackagePath registers a model whose files Model Serving writes and
// starts copying a checkpoint's weights into the version. It runs as the caller. A
// checkpoint's registration is idempotent per key: a repeat request with the same
// key and inputs continues it. A logged model's isn't: every request registers a
// new version. It leaves the version pending.
const registerModelPackagePath = "/api/2.0/serving-endpoints:registerModelPackage"

// stagingStatusPath reports the recorded staging progress of a model version, a
// read.
const stagingStatusPath = "/api/2.0/serving-endpoints:checkModelDeploymentStagingStatus"

// finalizeModelPackagePath finalizes a registered version once its weights are
// copied, so it can be served. It is idempotent: a finalized version is returned
// as it is.
const finalizeModelPackagePath = "/api/2.0/serving-endpoints:finalizeModelPackage"

// registrationPollInterval is how often air models register checks on a checkpoint's
// weights while they are staged.
const registrationPollInterval = 15 * time.Second

// ModelDeploymentStagingStatus states air models register acts on.
const (
	// stagingStateNotStaged: no staging record exists for the version.
	stagingStateNotStaged = "NOT_STAGED"
	// stagingStateInProgress: an upload is queued, running or waiting to be retried.
	stagingStateInProgress = "IN_PROGRESS"
	// stagingStateSucceeded: the upload is recorded as done.
	stagingStateSucceeded = "SUCCEEDED"
	// stagingStateFailed: the upload failed and won't be retried automatically.
	stagingStateFailed = "FAILED"
)

// registerModelPackageRequest is the RegisterModelPackageRequest body: the fields of
// the registration YAML, with the key. Without Engine, the checkpoint is served
// with dedicated inference.
type registerModelPackageRequest struct {
	ModelSource    string              `json:"model_source"`
	UCModel        string              `json:"uc_model"`
	Engine         *modelPackageEngine `json:"engine,omitempty"`
	IdempotencyKey string              `json:"idempotency_key,omitempty"`
}

// modelPackageEngine is the command that serves a checkpoint, the task it serves
// and the environment it runs on.
type modelPackageEngine struct {
	Environment modelPackageEnvironment `json:"environment"`
	Command     string                  `json:"command"`
	Task        string                  `json:"task,omitempty"`
}

// modelPackageEnvironment is a serverless environment version, such as 6 or
// databricks_ai_v6, and the packages to install.
type modelPackageEnvironment struct {
	Version      string   `json:"version"`
	Dependencies []string `json:"dependencies,omitempty"`
}

// registerModelPackageResponse is the RegisterModelPackageResponse body.
type registerModelPackageResponse struct {
	ModelID       string              `json:"model_id"`
	UCModel       string              `json:"uc_model"`
	ModelVersion  string              `json:"model_version"`
	Ready         bool                `json:"ready"`
	StagingStatus *modelStagingStatus `json:"staging_status,omitempty"`
}

type modelStagingStatus struct {
	State               string                 `json:"state,omitempty"`
	ModelArtifact       *artifactStagingStatus `json:"model_artifact,omitempty"`
	EnvironmentArtifact *artifactStagingStatus `json:"environment_artifact,omitempty"`
}

type artifactStagingStatus struct {
	State string `json:"state,omitempty"`
	// FailureMessage is the server's reason the artifact failed, a sentence for the
	// customer. The server sends it for a FAILED artifact only, and only when it knows one.
	FailureMessage string `json:"failure_message,omitempty"`
}

// finalizeModelPackageRequest is the FinalizeModelPackageRequest body.
type finalizeModelPackageRequest struct {
	UCModel      string `json:"uc_model"`
	ModelVersion string `json:"model_version"`
}

// finalizeModelPackageResponse is the FinalizeModelPackageResponse body, the
// fields air models register reads.
type finalizeModelPackageResponse struct {
	ModelVersion  string              `json:"model_version"`
	StagingStatus *modelStagingStatus `json:"staging_status,omitempty"`
}

// stagingStatusRequest is the CheckModelDeploymentStagingStatusRequest body.
type stagingStatusRequest struct {
	Model        string `json:"model"`
	ModelVersion string `json:"model_version"`
}

// stagingStatusResponse is the CheckModelDeploymentStagingStatusResponse body.
type stagingStatusResponse struct {
	Status *modelStagingStatus `json:"status,omitempty"`
}

// weightsState is the staging state of a checkpoint's weights, or "" before a
// response reports it.
func (r *registerModelPackageResponse) weightsState() string {
	if r.StagingStatus == nil || r.StagingStatus.ModelArtifact == nil {
		return ""
	}
	return r.StagingStatus.ModelArtifact.State
}

// environmentState is the staging state of the serving environment, or "" before
// a response reports it.
func (r *registerModelPackageResponse) environmentState() string {
	if r.StagingStatus == nil || r.StagingStatus.EnvironmentArtifact == nil {
		return ""
	}
	return r.StagingStatus.EnvironmentArtifact.State
}

// weightsFailureReason is the server's reason the weights failed to copy, or "" when
// they didn't fail or the server gives none.
func (r *registerModelPackageResponse) weightsFailureReason() string {
	if r.weightsState() != stagingStateFailed {
		return ""
	}
	return cleanFailureMessage(r.StagingStatus.ModelArtifact.FailureMessage)
}

// environmentFailureReason is the server's reason the serving environment failed to
// stage, or "" when it didn't fail or the server gives none.
func (r *registerModelPackageResponse) environmentFailureReason() string {
	if r.environmentState() != stagingStateFailed {
		return ""
	}
	return cleanFailureMessage(r.StagingStatus.EnvironmentArtifact.FailureMessage)
}

// cleanFailureMessage makes the server's reason for a failure fit to show. It is text
// from the server, so control characters are removed, as from any other server string,
// and a blank reason is no reason. Runs of whitespace, line breaks included, become one
// space first: removing a line break would glue the words either side of it. The second
// pass closes a gap that removing a control character left. A reason that doesn't end
// in punctuation gets a full stop, so it reads as a sentence wherever it is shown.
func cleanFailureMessage(message string) string {
	spaced := strings.Join(strings.Fields(message), " ")
	reason := strings.Join(strings.Fields(stripControl(spaced)), " ")
	if reason == "" {
		return reason
	}
	if last, _ := utf8.DecodeLastRuneInString(reason); strings.ContainsRune(".!?", last) {
		return reason
	}
	return reason + "."
}

// errStagingFailed reports that Model Serving couldn't copy a checkpoint's weights
// into the version.
var errStagingFailed = errors.New("staging failed")

// finalizeError is a failed request to finalize the registered version.
type finalizeError struct{ err error }

func (e *finalizeError) Error() string { return e.err.Error() }

func (e *finalizeError) Unwrap() error { return e.err }

// registerAndFinalize registers req's version and makes it ready to serve, calling
// progress with the registration response and every staging update. The
// checkpoint's weights are copied into the version after registering: while they
// are, it polls the staging status, a read. It then finalizes the version; the
// server checks that the version is ready to finalize. A version the server
// reports as ready is returned as it is. Each response's staging status replaces
// the last one, and a status without both artifacts' states is an error, not
// progress. It waits as long as ctx allows, so the caller sets the deadline. On
// error it returns nil when registering failed or returned a response it can't act
// on, and the registration response otherwise; an error coded STAGING_FAILED that
// matches errStagingFailed when staging failed, and a *finalizeError when
// finalizing did. A request without an idempotency key is refused before anything
// is sent.
func registerAndFinalize(ctx context.Context, w *databricks.WorkspaceClient, req registerModelPackageRequest, interval time.Duration, progress func(*registerModelPackageResponse)) (*registerModelPackageResponse, error) {
	// Only the key makes repeating a checkpoint's registration safe: without one, a
	// request that registered a version but lost its response would register another.
	if req.IdempotencyKey == "" {
		return nil, withCode(codeInvalidArgs, false, errors.New("registering a model version needs an idempotency key"))
	}
	apiClient, err := client.New(w.Config)
	if err != nil {
		return nil, withCode(codeInternalError, false, fmt.Errorf("failed to create API client: %w", err))
	}
	p := modelServingPoller{api: apiClient, headers: auth.WorkspaceIDHeaders(w.Config), interval: interval}
	// A logged model's registration isn't idempotent, so it is sent once: a repeat
	// after a lost response would register a second version and report only that one.
	register := p.post
	if strings.HasPrefix(req.ModelSource, loggedModelSourcePrefix) {
		register = p.postOnce
	}
	var resp registerModelPackageResponse
	if err := register(ctx, registerModelPackagePath, req, &resp); err != nil {
		return nil, err
	}
	if resp.ModelVersion == "" {
		return nil, withCode(codeInternalError, true, fmt.Errorf("registering a version of %s returned no version", req.UCModel))
	}
	if !modelVersionRe().MatchString(resp.ModelVersion) {
		return nil, withCode(codeInternalError, true, fmt.Errorf("registering a version of %s returned %q, which isn't a version number", req.UCModel, resp.ModelVersion))
	}
	if err := checkStagingStatus(resp.StagingStatus, req.UCModel, resp.ModelVersion); err != nil {
		return nil, err
	}
	progress(&resp)
	if resp.Ready {
		return &resp, nil
	}
	if err := p.waitForWeights(ctx, req.UCModel, &resp, progress); err != nil {
		return &resp, err
	}
	if resp.weightsState() == stagingStateFailed {
		return &resp, withCode(codeStagingFailed, true, errStagingFailed)
	}
	var finalized finalizeModelPackageResponse
	finalizeReq := finalizeModelPackageRequest{UCModel: req.UCModel, ModelVersion: resp.ModelVersion}
	if err := p.post(ctx, finalizeModelPackagePath, finalizeReq, &finalized); err != nil {
		return &resp, &finalizeError{err}
	}
	if finalized.ModelVersion != resp.ModelVersion {
		return &resp, &finalizeError{withCode(codeInternalError, true, fmt.Errorf("the server finalized version %q instead", finalized.ModelVersion))}
	}
	if err := checkStagingStatus(finalized.StagingStatus, req.UCModel, resp.ModelVersion); err != nil {
		return &resp, &finalizeError{err}
	}
	resp.Ready = true
	resp.StagingStatus = finalized.StagingStatus
	return &resp, nil
}

// knownStagingStates are the artifact states the staging status API reports.
var knownStagingStates = []string{stagingStateNotStaged, stagingStateInProgress, stagingStateSucceeded, stagingStateFailed}

// checkStagingStatus checks that status, from a response about version of model,
// reports a known state for both the weights and the serving environment, as the
// server always does. Anything else is a response air models register can't act on,
// so it fails rather than being read as progress until the timeout.
func checkStagingStatus(status *modelStagingStatus, model, version string) error {
	var problem string
	switch {
	case status == nil:
		problem = "it has no staging status"
	case status.ModelArtifact == nil || status.ModelArtifact.State == "":
		problem = "its staging status has no state for the weights"
	case !slices.Contains(knownStagingStates, status.ModelArtifact.State):
		problem = fmt.Sprintf("its staging status has an unknown state %q for the weights", status.ModelArtifact.State)
	case status.EnvironmentArtifact == nil || status.EnvironmentArtifact.State == "":
		problem = "its staging status has no state for the serving environment"
	case !slices.Contains(knownStagingStates, status.EnvironmentArtifact.State):
		problem = fmt.Sprintf("its staging status has an unknown state %q for the serving environment", status.EnvironmentArtifact.State)
	default:
		return nil
	}
	return withCode(codeInternalError, true, fmt.Errorf("air models register can't read Model Serving's response about version %s of %s: %s", textutil.EscapeControlOneLine(version), model, problem))
}

// modelServingPoller sends the requests of a registration that can take many
// minutes.
type modelServingPoller struct {
	api      *client.DatabricksClient
	headers  map[string]string
	interval time.Duration
}

// waitForWeights polls the staging status of resp's version of model, replacing
// resp's status with each one, until its weights are copied, failed to copy, or
// have no staging record. resp's status was checked, and so is each new one.
func (p modelServingPoller) waitForWeights(ctx context.Context, model string, resp *registerModelPackageResponse, progress func(*registerModelPackageResponse)) error {
	statusReq := stagingStatusRequest{Model: model, ModelVersion: resp.ModelVersion}
	for resp.weightsState() == stagingStateInProgress {
		if err := sleepOrCancel(ctx, p.interval); err != nil {
			return err
		}
		var status stagingStatusResponse
		if err := p.post(ctx, stagingStatusPath, statusReq, &status); err != nil {
			return err
		}
		if err := checkStagingStatus(status.Status, model, resp.ModelVersion); err != nil {
			return err
		}
		resp.StagingStatus = status.Status
		progress(resp)
	}
	return nil
}

// post sends a request, repeating it after a transient failure the SDK doesn't
// retry: a wait of many minutes outlasts the SDK's own retries. The requests air
// register sends here are safe to repeat: a checkpoint's registration is idempotent
// per key, the status is a read, and finalizing a finalized version returns it.
func (p modelServingPoller) post(ctx context.Context, path string, body, out any) error {
	_, err := retry.With(ctx, transientModelRequest, func(context.Context) (struct{}, error) {
		return struct{}{}, p.api.Do(ctx, http.MethodPost, path, p.headers, nil, body, out)
	})
	return describeEmptyAPIError(err)
}

// postOnce sends a request that isn't safe to repeat, once: without post's retries
// and without the SDK's. The SDK repeats any request after a 429, a 503 or a
// connection that was reset or timed out, and the last two can follow a request
// the server acted on. It can't repeat a body it can't rewind, so the body goes
// out as a plain stream.
func (p modelServingPoller) postOnce(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return withCode(codeInternalError, false, err)
	}
	headers := map[string]string{"Content-Type": "application/json"}
	maps.Copy(headers, p.headers)
	// A stream has no length of its own, and the request would be sent chunked.
	sized := func(r *http.Request) error {
		r.ContentLength = int64(len(raw))
		return nil
	}
	err = p.api.Do(ctx, http.MethodPost, path, headers, nil, struct{ io.Reader }{bytes.NewReader(raw)}, out, sized)
	// The SDK joins a failure it would have repeated with its failure to rewind
	// the body.
	if joined, ok := errors.AsType[interface {
		error
		Unwrap() []error
	}](err); ok {
		err = joined.Unwrap()[0]
	}
	return describeEmptyAPIError(err)
}
