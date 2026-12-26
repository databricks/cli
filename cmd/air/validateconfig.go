package aircmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/common"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/httpclient/traceparent"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// validateConfigPath is AiTrainingService's pre-flight: it checks a training
// config server-side and returns the problems, without submitting. Called with a
// raw client.Do because the SDK does not model AiTrainingService.
const validateConfigPath = "/api/2.0/ai-training/config:validate"

const dryRunValidationMaxAttempts = 2

const submissionValidationTimeout = 5 * time.Second

type dryRunValidationAttemptBudgetKey struct{}

func armDryRunValidationAttemptBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, dryRunValidationAttemptBudgetKey{}, new(int))
}

func allowDryRunValidationRetry(ctx context.Context) bool {
	attempts, ok := ctx.Value(dryRunValidationAttemptBudgetKey{}).(*int)
	if !ok {
		return false
	}
	*attempts++
	return *attempts < dryRunValidationMaxAttempts
}

// configFieldError is one problem the server found, addressed to the config
// field that caused it. Mirrors the proto FieldError.
type configFieldError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	Code    string `json:"code"`
}

// configValidationError is the server's field errors for a config, kept so a caller can act on one.
type configValidationError struct {
	fieldErrors []configFieldError
}

func (e *configValidationError) Error() string { return formatConfigErrors(e.fieldErrors) }

type validateConfigResponse struct {
	Errors []configFieldError `json:"errors"`
	// AwaitCliLaunchCommandPath is true when the server waits for a CLI launch command_path, so
	// a speculative submit may go before its launch files upload.
	AwaitCliLaunchCommandPath bool `json:"await_cli_launch_command_path,omitempty"`
}

type validationAuthenticationError struct {
	err error
}

func (e *validationAuthenticationError) Error() string { return e.err.Error() }
func (e *validationAuthenticationError) Unwrap() error { return e.err }

// validationUnavailableError means the backend check could not finish.
type validationUnavailableError struct {
	err       error
	retryable bool
}

func (e *validationUnavailableError) Error() string { return e.err.Error() }
func (e *validationUnavailableError) Unwrap() error { return e.err }

func asValidationUnavailable(err error, retryable bool) error {
	return &validationUnavailableError{
		err:       fmt.Errorf("config validation unavailable: %w", err),
		retryable: retryable,
	}
}

func validationUnavailable(err error) (*validationUnavailableError, bool) {
	return errors.AsType[*validationUnavailableError](err)
}

// preflightValidate checks the config against the backend before submission, so
// a bad config fails with the server's own field-level errors.
//
// Availability failures fail open: they report unavailable with a nil error, and
// the caller decides how to warn. Caller failures and field errors block.
func preflightValidate(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig, commandPath string, containers []submittedContainer, idempotencyToken string) (unavailable bool, err error) {
	validationCtx, cancel := context.WithTimeout(ctx, submissionValidationTimeout)
	defer cancel()

	err = validateConfigOnce(validationCtx, w, cfg, commandPath, containers, idempotencyToken)
	if unavailable, _ := classifyValidationFailure(err); unavailable {
		return true, nil
	}
	return false, err
}

func validateConfigOnce(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig, commandPath string, containers []submittedContainer, idempotencyToken string) error {
	clientCfg, err := config.HTTPClientConfigFromConfig(w.Config)
	if err != nil {
		return fmt.Errorf("failed to create API client: %w", err)
	}

	requestBody, err := common.NewRequestBody(validateConfigRequest(ctx, cfg, commandPath, containers, idempotencyToken))
	if err != nil {
		return fmt.Errorf("failed to validate config: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, validateConfigPath, requestBody.Reader)
	if err != nil {
		return fmt.Errorf("failed to validate config: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", requestBody.ContentType)
	if clientCfg.AuthVisitor != nil {
		// Some SDK OAuth visitors refresh with context.Background(). For those
		// providers, acquire the token with the preflight context first.
		switch w.Config.AuthType {
		case auth.AuthTypePat, auth.AuthTypeBasic, "noop", auth.AuthTypeAzureCli, auth.AuthTypeAzureMSI, auth.AuthTypeAzureSecret, auth.AuthTypeGoogleCreds, auth.AuthTypeGoogleID:
		default:
			token, err := w.Config.GetTokenSource().Token(req.Context())
			if err != nil {
				return &validationAuthenticationError{fmt.Errorf("failed to validate config: %w", err)}
			}
			token.SetAuthHeader(req)
		}
		if err := clientCfg.AuthVisitor(req); err != nil {
			return &validationAuthenticationError{fmt.Errorf("failed to validate config: %w", err)}
		}
	}
	for _, visitor := range clientCfg.Visitors {
		if err := visitor(req); err != nil {
			return fmt.Errorf("failed to validate config: %w", err)
		}
	}
	for key, value := range auth.WorkspaceIDHeaders(w.Config) {
		req.Header.Set(key, value)
	}
	req.Header.Set("User-Agent", useragent.FromContext(req.Context()))
	traceparent.AddTraceparent(req)

	// Send through an SDK client so the request reuses the connection the CLI's
	// other calls already opened, instead of a new TCP and TLS handshake. It makes
	// one attempt: the SDK retries some connection errors whatever ErrorRetriable
	// says, so a minimal retry window stops it after the first.
	clientCfg.ErrorRetriable = func(context.Context, error) bool { return false }
	clientCfg.TransientErrors = nil
	clientCfg.RetryTimeout = time.Nanosecond
	resp, err := (&http.Client{Transport: httpclient.NewApiClient(clientCfg)}).Do(req)
	if err != nil {
		return fmt.Errorf("failed to validate config: %w", err)
	}
	defer resp.Body.Close()
	responseBody, err := common.NewResponseWrapper(resp, requestBody)
	if err != nil {
		err = fmt.Errorf("failed to validate config: %w", err)
		if errors.Is(err, context.Canceled) {
			return err
		}
		if resp.StatusCode >= 400 {
			return &apierr.APIError{
				StatusCode: resp.StatusCode,
				Message:    err.Error(),
			}
		}
		return asValidationUnavailable(err, true)
	}
	if err := apierr.GetAPIError(ctx, responseBody); err != nil {
		return fmt.Errorf("failed to validate config: %w", err)
	}

	var result validateConfigResponse
	if err := json.Unmarshal(responseBody.DebugBytes, &result); err != nil {
		return asValidationUnavailable(fmt.Errorf("failed to validate config: %w", err), true)
	}
	noteSubmitFirstCapability(ctx, w.Config.Host, result.AwaitCliLaunchCommandPath)
	if len(result.Errors) == 0 {
		return nil
	}
	return &configValidationError{fieldErrors: result.Errors}
}

func newDryRunValidationClient(w *databricks.WorkspaceClient) (*client.DatabricksClient, error) {
	clientCfg, err := config.HTTPClientConfigFromConfig(w.Config)
	if err != nil {
		return nil, err
	}
	clientCfg.TransientErrors = nil
	clientCfg.ErrorRetriable = func(ctx context.Context, err error) bool {
		apiErr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return false
		}
		if apiErr.StatusCode != http.StatusTooManyRequests && apiErr.StatusCode != http.StatusServiceUnavailable {
			return false
		}
		return allowDryRunValidationRetry(ctx)
	}
	return client.NewWithClient(w.Config, httpclient.NewApiClient(clientCfg))
}

func validateDryRunConfig(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig, commandPath string, containers []submittedContainer, idempotencyToken string, timeout time.Duration) error {
	apiClient, err := newDryRunValidationClient(w)
	if err != nil {
		return fmt.Errorf("failed to create API client: %w", err)
	}

	validationCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	validationCtx = armDryRunValidationAttemptBudget(validationCtx)

	err = validateConfig(validationCtx, apiClient, cfg, commandPath, containers, idempotencyToken)
	if unavailable, retryable := classifyValidationFailure(err); unavailable {
		return asValidationUnavailable(err, retryable)
	}
	return err
}

// validateConfig performs the current backend validation without client-side
// availability fallbacks. The legacy response reports field errors only; it
// cannot yet distinguish complete success from skipped backend dependencies.
func validateConfig(ctx context.Context, apiClient *client.DatabricksClient, cfg *runConfig, commandPath string, containers []submittedContainer, idempotencyToken string) error {
	var resp validateConfigResponse
	err := apiClient.Do(ctx, http.MethodPost, validateConfigPath, auth.WorkspaceIDHeaders(apiClient.Config), nil, validateConfigRequest(ctx, cfg, commandPath, containers, idempotencyToken), &resp)
	if err != nil {
		return fmt.Errorf("failed to validate config: %w", err)
	}
	if len(resp.Errors) == 0 {
		return nil
	}
	return &configValidationError{fieldErrors: resp.Errors}
}

// classifyValidationFailure separates service failures from caller errors and
// reports whether retrying the same request may succeed.
func classifyValidationFailure(err error) (unavailable, retryable bool) {
	if errors.Is(err, context.Canceled) {
		return false, false
	}
	if unavailable, ok := validationUnavailable(err); ok {
		return true, unavailable.retryable
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true, true
	}
	if _, ok := errors.AsType[*validationAuthenticationError](err); ok {
		return false, false
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		if _, ok := errors.AsType[*apierr.APIError](err); !ok {
			return true, true
		}
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false, false
	}
	if apiErr.ErrorCode == "FEATURE_DISABLED" ||
		apiErr.StatusCode == http.StatusNotFound ||
		apiErr.StatusCode == http.StatusNotImplemented {
		return true, false
	}
	if apiErr.StatusCode == http.StatusRequestTimeout ||
		apiErr.StatusCode == http.StatusTooManyRequests ||
		apiErr.StatusCode >= 500 {
		return true, true
	}
	return false, false
}

// validateConfigRequest builds the {task, run_options, environment} body from the user's config. commandPath is
// the workspace path where the command script will be uploaded; the caller computes it before this
// call so the server can validate the real path. `parameters` is intentionally omitted: it is
// free-form nested hyperparameters uploaded as a YAML file at submit, not the proto's string map.
func validateConfigRequest(ctx context.Context, cfg *runConfig, commandPath string, containers []submittedContainer, idempotencyToken string) map[string]any {
	compute := map[string]any{}
	if cfg.Compute != nil {
		compute["accelerator_type"] = cfg.Compute.AcceleratorType
		compute["accelerator_count"] = cfg.Compute.NumAccelerators
		putOpt(compute, "accelerator_pool_id", cfg.Compute.AcceleratorPoolID)
	}
	deployment := map[string]any{"compute": compute}
	if cfg.Command != nil {
		deployment["command_path"] = commandPath
	} else if len(containers) > 0 {
		raw := make([]any, 0, len(containers))
		for _, container := range containers {
			raw = append(raw, map[string]any{
				"name":                     container.Name,
				"command_path":             container.CommandPath,
				"ranks":                    container.Ranks,
				"unity_catalog_image_path": container.UnityCatalogImagePath,
			})
		}
		deployment["containers"] = raw
	}
	task := map[string]any{
		"experiment":  cfg.ExperimentName,
		"deployments": []any{deployment},
	}
	if cfg.Compute != nil {
		// priority_class rides on the ai_runtime_task (task-level), not the deployment
		// compute where accelerator_pool_id lives.
		putOpt(task, "priority_class", cfg.Compute.PriorityClass)
	}
	// As in the submit request: the backend validates the task as an interactive session only
	// when this is present.
	if cfg.interactive != nil {
		task["interactive"] = cfg.interactive.body()
	}
	putOpt(task, "mlflow_run", cfg.MLflowRunName)
	putOpt(task, "mlflow_experiment_directory", cfg.MLflowExperimentDirectory)
	putOpt(task, "mlflow_artifact_location", cfg.MLflowArtifactLocation)
	if image := cfg.unityCatalogImagePath(); image != "" {
		task["unity_catalog_image_path"] = image
	}
	runtimeVersion, _ := cfg.runtimeVersion()
	dependencies, _ := cfg.inlineDependencies()

	return map[string]any{
		"task":        task,
		"run_options": validateConfigRunOptions(cfg, idempotencyToken),
		"environment": buildRunEnvironment(dlRuntimeImage(ctx, runtimeVersion), dependencies),
	}
}

// validateConfigRunOptions includes the effective idempotency token and any
// run-level fields the user set.
func validateConfigRunOptions(cfg *runConfig, idempotencyToken string) map[string]any {
	runOptions := map[string]any{"idempotency_token": idempotencyToken}
	putOpt(runOptions, "max_retries", cfg.MaxRetries)
	putOpt(runOptions, "timeout_minutes", cfg.TimeoutMinutes)
	putOpt(runOptions, "usage_policy_name", cfg.UsagePolicyName)
	putOpt(runOptions, "usage_policy_id", cfg.UsagePolicyID)
	if len(cfg.EnvVariables) > 0 {
		runOptions["env_variables"] = cfg.EnvVariables
	}
	if len(cfg.Secrets) > 0 {
		runOptions["secrets"] = cfg.Secrets
	}
	return runOptions
}

// putOpt sets key to the pointer's value only when it is non-nil, so an unset
// config field is left out of the request rather than sent as a zero value.
func putOpt[T any](m map[string]any, key string, value *T) {
	if value != nil {
		m[key] = *value
	}
}

// formatConfigErrors renders the field errors as one message, one problem per
// line, each pointing at the config field the user wrote.
func formatConfigErrors(fieldErrors []configFieldError) string {
	var b strings.Builder
	b.WriteString("config validation failed:")
	for _, e := range fieldErrors {
		b.WriteString("\n  ")
		if e.Path != "" {
			b.WriteString(e.Path)
			b.WriteString(": ")
		}
		b.WriteString(e.Message)
	}
	return b.String()
}
