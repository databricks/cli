package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/appdeploy"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/apps"
)

// AppState is the state type for App resources. source_code_path and git_source come from
// apps.App; config, lifecycle, thumbnail and source_code_digest are DABs-only additions
// persisted in state.
// thumbnail is the base64-encoded image; state keeps only its hash (hashed_fields in apps.yml).
// source_code_digest is the digest of the local files behind source_code_path as of the last
// app deployment the bundle made, set while lifecycle.started is true or a reference to another
// resource's field (see ResolveAppSourceCodeDigests). A change to it is what plans an update,
// and with it a new app deployment, when only the source files changed.
type AppState struct {
	apps.App
	Config           *resources.AppConfig `json:"config,omitempty"`
	Lifecycle        *StateLifecycle      `json:"lifecycle,omitempty"`
	Thumbnail        string               `json:"thumbnail,omitempty"`
	SourceCodeDigest string               `json:"source_code_digest,omitempty"`
}

// AppRemote extends apps.App with the same DABs-only fields as AppState so they
// appear in RemoteType and can be used for $resource resolution and drift detection.
type AppRemote struct {
	apps.App
	Config    *resources.AppConfig `json:"config,omitempty"`
	Lifecycle *StateLifecycle      `json:"lifecycle,omitempty"`
}

// Custom marshalers needed because embedded apps.App has its own MarshalJSON
// which would otherwise take over and ignore the additional fields.
func (s *AppState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s AppState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (r *AppRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, r)
}

func (r AppRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(r)
}

type ResourceApp struct {
	client *databricks.WorkspaceClient
}

func (*ResourceApp) New(client *databricks.WorkspaceClient) *ResourceApp {
	return &ResourceApp{client: client}
}

func (*ResourceApp) PrepareState(input *resources.App) *AppState {
	s := &AppState{
		App:              input.App,
		Config:           input.Config,
		Lifecycle:        nil,
		Thumbnail:        input.Thumbnail,
		SourceCodeDigest: input.SourceCodeDigest,
	}
	if input.Lifecycle != nil && input.Lifecycle.Started != nil {
		s.Lifecycle = &StateLifecycle{Started: input.Lifecycle.Started}
	}
	return s
}

// RemapState maps the remote AppRemote to AppState for diff comparison.
// DoRead populates config, git_source, and source_code_path from the active
// deployment when one exists, enabling drift detection for out-of-band redeploys.
// Started is derived from compute status so the planner can detect start/stop changes.
func (*ResourceApp) RemapState(remote *AppRemote) *AppState {
	return &AppState{
		App:              remote.App,
		Config:           remote.Config,
		Lifecycle:        remote.Lifecycle,
		Thumbnail:        "",
		SourceCodeDigest: "",
	}
}

func (r *ResourceApp) DoRead(ctx context.Context, id string) (*AppRemote, error) {
	app, err := r.client.Apps.GetByName(ctx, id)
	if err != nil {
		return nil, err
	}
	started := !isComputeStopped(app)
	remote := &AppRemote{
		App:       *app,
		Config:    nil,
		Lifecycle: &StateLifecycle{Started: &started},
	}
	if app.ActiveDeployment != nil {
		// The source code path in active deployment is snapshotted version of the source code path in the app.
		// We need to use the default source code path to get the correct source code path for drift detection.
		remote.SourceCodePath = app.DefaultSourceCodePath
		remote.GitSource = app.ActiveDeployment.GitSource
		remote.Config = deploymentToAppConfig(app.ActiveDeployment)
	}
	return remote, nil
}

// appRequestBody returns config.App with the deploy-only fields cleared. source_code_path
// and git_source became part of apps.App in SDK v0.175, but DABs applies them through the
// Deploy API (see manageLifecycle), so they must not ride along in create/update bodies.
// ForceSendFields is cloned and stripped of SourceCodePath because the SDK's JSON
// unmarshal (used when loading the plan) adds every present basic-type field to
// ForceSendFields, which would otherwise force "source_code_path": "" into the body.
func appRequestBody(config *AppState) apps.App {
	app := config.App
	app.SourceCodePath = ""
	app.GitSource = nil
	app.ForceSendFields = slices.DeleteFunc(slices.Clone(app.ForceSendFields), func(s string) bool {
		return s == "SourceCodePath"
	})
	return app
}

func (r *ResourceApp) DoCreate(ctx context.Context, config *AppState) (string, *AppRemote, error) {
	// Start app compute only when lifecycle.started=true is explicit.
	// For nil (omitted) or false, use no_compute=true (do not start compute).
	noCompute := config.Lifecycle == nil || config.Lifecycle.Started == nil || !*config.Lifecycle.Started
	request := apps.CreateAppRequest{
		App:             appRequestBody(config),
		NoCompute:       noCompute,
		ForceSendFields: nil,
	}

	c := &appCreate{
		client:         r.client,
		name:           config.Name,
		request:        request,
		uncertainErr:   nil,
		uncertainSince: time.Time{},
		lookedUp:       nil,
		lookedUpErr:    nil,
		haveLookup:     false,
		warned:         false,
		notFoundReads:  0,
	}
	// An app can stay DELETING for up to ~20 minutes (see Status).
	app, err := retry.Run(ctx, computeSettleTimeout, retry.Continues, c.attempt)
	if err != nil {
		return "", nil, err
	}

	// Recorded without source_code_digest until the app is deployed, and without the thumbnail
	// until it is uploaded, so a deploy that fails or is killed before either leaves the next
	// deploy to finish it.
	partial := *config
	partial.SourceCodeDigest = ""
	if config.Thumbnail != "" {
		partial.Thumbnail = ""
		Progress(ctx, app.Name, &partial, "uploading its thumbnail")
		// DoCreate is not retried after Progress, so retry the upload here; it is idempotent.
		_, err := retry.With(ctx, retry.IsTransient, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, r.updateThumbnail(ctx, app.Name, config.Thumbnail)
		})
		if err != nil {
			return "", nil, err
		}
		partial.Thumbnail = config.Thumbnail
	}

	Progress(ctx, app.Name, &partial, "deploying it")
	remote, _, err := WaitCapped(ctx, "its creation", func(ctx context.Context) (*AppRemote, error) {
		return retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*AppRemote, error) {
			return r.waitAfterCreate(ctx, config)
		})
	})
	return app.Name, remote, withMissingServicePrincipalHint(err, config.Name)
}

// appCreate is one DoCreate of an app, across the create attempts that its retrier makes.
type appCreate struct {
	client  *databricks.WorkspaceClient
	name    string
	request apps.CreateAppRequest

	// uncertainErr is the first create error that left it unknown whether the app was created,
	// and uncertainSince is when that attempt's request was sent. Any attempt from then on may
	// land late, so a later "already exists" can be for our own app, and only an app created
	// since then can be ours: the attempts before it were rejected or not applied.
	uncertainErr   error
	uncertainSince time.Time

	// The lookup that the DELETING check in attempt made, handed to recovery's first lookup so
	// that every uncertain create costs one GET.
	lookedUp    *apps.App
	lookedUpErr error
	haveLookup  bool

	// warned is set once the wait for a DELETING app has been logged, and notFoundReads counts the
	// reads that found no app after a rejected create (see maxAppCreateRetriesAfterNotFound).
	warned        bool
	notFoundReads int
}

// attempt is one try of the retrier in DoCreate.
func (c *appCreate) attempt(ctx context.Context) (*apps.App, error) {
	sent := time.Now()
	app, err := c.send(ctx)
	recovered := false
	if err != nil && isUncertainCreateError(ctx, err) {
		if c.uncertainErr == nil {
			c.uncertainErr, c.uncertainSince = err, sent
		}
		// An app that is DELETING holds the name but is not ours: wait for the deletion, as
		// for a create rejected with "already exists", rather than reject it in recovery. The
		// lookup is retried as recovery's own is, so a transient failure does not skip the wait.
		existingApp, getErr := retry.With(ctx, isUncertainCreateError, c.getByName)
		if getErr == nil && isAppDeleting(existingApp) {
			return nil, c.waitForDeletion(ctx)
		}
		if getErr != nil && !apierr.IsMissing(getErr) {
			// What recovery does when its lookup fails, without repeating the retries.
			log.Warnf(ctx, "checking whether %s was created: %s", c.recoveryName(), getErr)
			return nil, retries.Halt(err)
		}
		app, err = c.recoverFound(ctx, existingApp, getErr)
		recovered = true
	}
	if err != nil && IsAlreadyExists(err) && c.uncertainErr == nil && httptransport.WriteMayHaveApplied(ctx) {
		// The SDK repeated this attempt's request on its own after a failure that may come after
		// the backend applied it, so the app that holds the name can be ours.
		c.uncertainErr, c.uncertainSince = err, sent
	}
	if err != nil {
		// Without an uncertain create of ours, a create rejected because an app being deleted holds
		// the name is repeated by the framework once it is gone (name_field). After one, the app
		// that holds the name can be ours, which only this DoCreate can tell: it knows when the
		// uncertain request was sent.
		if IsAlreadyExists(err) && c.uncertainErr != nil {
			existingApp, getErr := c.getByName(ctx)
			if getErr != nil {
				// If we can't get the app (e.g., it was just deleted), retry the create
				if apierr.IsMissing(getErr) && c.notFoundReads < maxAppCreateRetriesAfterNotFound {
					c.notFoundReads++
					return nil, retries.Continues("app was deleted, retrying create")
				}
				return nil, retries.Halt(err)
			}
			if isAppDeleting(existingApp) {
				return nil, c.waitForDeletion(ctx)
			}
			// An earlier attempt's request may have landed after the deletion it waited for,
			// so the app that holds the name can be ours.
			if !recovered {
				app, err = c.recoverFound(ctx, existingApp, nil)
				if err != nil {
					return nil, retries.Halt(err)
				}
				return app, nil
			}
			// App exists and is not being deleted - this is a hard error
			return nil, retries.Halt(err)
		}
		return nil, retries.Halt(err)
	}
	return app, nil
}

// waitForDeletion logs, once per DoCreate, that the create waits for a DELETING app that holds the
// name, and returns the retrier's signal to repeat the create.
func (c *appCreate) waitForDeletion(ctx context.Context) *retries.Err {
	if !c.warned {
		c.warned = true
		log.Warnf(ctx, "%s", appDeletingRetryMessage(c.name))
	}
	return retries.Continues("app is deleting, retrying create")
}

// send sends the create request.
func (c *appCreate) send(ctx context.Context) (*apps.App, error) {
	waiter, err := c.client.Apps.Create(ctx, c.request)
	if err != nil {
		return nil, err
	}
	return waiter.Response, nil
}

func (c *appCreate) getByName(ctx context.Context) (*apps.App, error) {
	return c.client.Apps.GetByName(ctx, c.name)
}

func (c *appCreate) recoveryName() string {
	return "app " + c.name
}

// recoverFound runs recovery for the found lookup result, as after uncertainErr. App names are
// chosen by the bundle and unique in the workspace, so a create request that fails without
// saying whether it was applied is recovered by name.
func (c *appCreate) recoverFound(ctx context.Context, found *apps.App, foundErr error) (*apps.App, error) {
	c.lookedUp, c.lookedUpErr, c.haveLookup = found, foundErr, true
	return recoverCreate(ctx, createRecovery[apps.App, *apps.App]{
		name:          c.recoveryName(),
		start:         c.uncertainSince,
		get:           c.recoveryGet,
		createTime:    appCreateTime,
		alreadyExists: IsAlreadyExists,
		createdBy:     appCreatedBy,
		use:           useFound[apps.App],
		create:        repeatCreate(c.send),
	}, c.uncertainErr)
}

// recoveryGet is recovery's lookup: the handed-over lookup first, then fresh ones.
func (c *appCreate) recoveryGet(ctx context.Context) (*apps.App, error) {
	if c.haveLookup {
		c.haveLookup = false
		return c.lookedUp, c.lookedUpErr
	}
	return c.getByName(ctx)
}

func appCreateTime(found *apps.App) (time.Time, bool) {
	return rfc3339Time(found.CreateTime)
}

func appCreatedBy(found *apps.App) string {
	return found.Creator
}

func (r *ResourceApp) updateThumbnail(ctx context.Context, name, thumbnail string) error {
	_, err := r.client.Apps.UpdateAppThumbnail(ctx, apps.UpdateAppThumbnailRequest{
		Name:         name,
		AppThumbnail: &apps.AppThumbnail{Thumbnail: thumbnail, ForceSendFields: nil},
	})
	return err
}

var appThumbnailPath = structpath.MustParsePath("thumbnail")

// UpdateMaskFields lists the App fields UpdateApp may change. The deploy-only fields
// source_code_path and git_source are left out; see appRequestBody.
var UpdateMaskFields = []string{
	"description",
	"budget_policy_id",
	"usage_policy_id",
	"resources",
	"user_api_scopes",
	"compute_size",
	"compute_min_instances",
	"compute_max_instances",
	"git_repository",
	"telemetry_export_destinations",
}

// appUserApiScopesPath is the state path of user_api_scopes, used to detect scope changes.
var appUserApiScopesPath = structpath.MustParsePath("user_api_scopes")

// The state paths of the scaling fields, used to detect their removal from the config.
var (
	appComputeMinInstancesPath = structpath.MustParsePath("compute_min_instances")
	appComputeMaxInstancesPath = structpath.MustParsePath("compute_max_instances")
)

// appUpdateMask returns the update mask for an app update request. compute_size is a
// backend default (see configs/apps.yml), so when the bundle does not declare it the field
// is left out of the mask. Naming it while the body omits it asks the backend to reset the
// size to its default on every deploy, even when the app was resized out of band.
//
// compute_min_instances and compute_max_instances follow the same rule. Naming them with no
// value asks the backend to disable scaling, which it rejects once the app is scalable, so
// every deploy of an app scaled outside the bundle would fail. An explicit 0 in the config is
// still sent, and so is a removal the plan shows: the backend then rejects it with its own
// error rather than the deploy reporting an update it never made.
//
// user_api_scopes follows the same rule, because scopes such as "jobs" can only be added
// outside this API and naming the field with no value in the body clears them. The one
// exception is a bundle that removed its scopes: the plan then has a change for the field,
// and the mask is what clears it.
func appUpdateMask(app *apps.App, entry *PlanEntry) string {
	writeScopes := len(app.UserApiScopes) > 0 || entry.Changes.HasChange(appUserApiScopesPath)
	fields := slices.DeleteFunc(slices.Clone(UpdateMaskFields), func(f string) bool {
		switch f {
		case "compute_size":
			return app.ComputeSize == ""
		case "compute_min_instances":
			return app.ComputeMinInstances == 0 && !slices.Contains(app.ForceSendFields, "ComputeMinInstances") &&
				!entry.Changes.HasChange(appComputeMinInstancesPath)
		case "compute_max_instances":
			return app.ComputeMaxInstances == 0 && !slices.Contains(app.ForceSendFields, "ComputeMaxInstances") &&
				!entry.Changes.HasChange(appComputeMaxInstancesPath)
		case "user_api_scopes":
			return !writeScopes
		}
		return false
	})
	return strings.Join(fields, ",")
}

func (r *ResourceApp) DoUpdate(ctx context.Context, id string, config *AppState, entry *PlanEntry) (*AppRemote, error) {
	return nil, withMissingServicePrincipalHint(r.doUpdate(ctx, id, config, entry), id)
}

func (r *ResourceApp) doUpdate(ctx context.Context, id string, config *AppState, entry *PlanEntry) error {
	alreadyStarted := remoteIsStarted(entry)
	// Deploy-only fields (source_code_path, config, git_source, lifecycle) are excluded
	// from the request body; see appRequestBody.
	if hasAppChanges(entry) {
		app := appRequestBody(config)
		request := apps.AsyncUpdateAppRequest{
			App:        &app,
			AppName:    id,
			UpdateMask: appUpdateMask(&app, entry),
		}
		var updateWaiter *apps.WaitGetUpdateAppSucceeded[apps.AppUpdate]
		settled, err := r.retryWhileComputeSettles(ctx, id, func() error {
			var err error
			updateWaiter, err = r.client.Apps.CreateUpdate(ctx, request)
			return err
		})
		if err != nil {
			return err
		}
		// The plan-time compute state is stale if the compute moved while we waited.
		if settled != nil {
			alreadyStarted = !isComputeStopped(settled)
		}

		response, err := retry.Wait(ctx, appdeploy.UpdateTimeout, "update of app "+id, retry.SDKPoll(updateWaiter.Poll), nil)
		if err != nil {
			return err
		}

		if response.Status.State != apps.AppUpdateUpdateStatusUpdateStateSucceeded {
			return fmt.Errorf("update status: %s: %s", response.Status.State, response.Status.Message)
		}
	}

	if entry.Changes.HasChange(appThumbnailPath) {
		var err error
		if config.Thumbnail == "" {
			err = r.client.Apps.DeleteAppThumbnail(ctx, apps.DeleteAppThumbnailRequest{Name: id})
		} else {
			err = r.updateThumbnail(ctx, id, config.Thumbnail)
		}
		if err != nil {
			return err
		}
	}

	return r.manageLifecycle(ctx, id, config, alreadyStarted)
}

// missingServicePrincipalMessage is part of the backend error for an app whose service
// principal is gone. The backend reports it as a generic 400 BAD_REQUEST or as a compute
// ERROR status message, so there is no error code or sentinel to match on. Such an app
// cannot be updated or started again, only recreated.
const missingServicePrincipalMessage = "service principal does not exist or is deleted"

func withMissingServicePrincipalHint(err error, name string) error {
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), missingServicePrincipalMessage) {
		return err
	}
	return fmt.Errorf("%w\n\nThe app cannot be updated or started without its service principal. "+
		"To recreate the app, delete it with \"databricks apps delete %s\", wait for the deletion to finish, "+
		"and run \"databricks bundle deploy\" again, using the same profile and target as for this deploy. "+
		"Deleting the app also deletes its deployment history", err, name)
}

func (r *ResourceApp) manageLifecycle(ctx context.Context, id string, config *AppState, alreadyStarted bool) error {
	if config.Lifecycle == nil || config.Lifecycle.Started == nil {
		return nil
	}

	desiredStarted := *config.Lifecycle.Started
	if desiredStarted {
		// lifecycle.started=true: ensure the app compute is running and deploy the latest code.
		if !alreadyStarted {
			startedApp, err := appdeploy.Start(ctx, r.client, id, nil)
			if err != nil {
				return err
			}
			if err := appdeploy.WaitForDeploymentToComplete(ctx, r.client, startedApp); err != nil {
				return err
			}
		}
		deployment := appdeploy.BuildDeployment(config.SourceCodePath, config.Config, config.GitSource)
		// The compute can still be starting, as after a deploy whose wait for a new app failed.
		if _, err := r.retryWhileComputeSettles(ctx, id, func() error {
			return appdeploy.Deploy(ctx, r.client, id, deployment)
		}); err != nil {
			return err
		}
	} else {
		// lifecycle.started=false: ensure the app compute is stopped.
		if alreadyStarted {
			stopWaiter, err := r.client.Apps.Stop(ctx, apps.StopAppRequest{Name: id})
			if err != nil {
				return err
			}
			if _, err = appdeploy.WaitStopped(ctx, stopWaiter, appdeploy.StopTimeout, nil); err != nil {
				return err
			}
		}
	}

	return nil
}

// hasAppChanges reports whether the plan entry contains any Update changes
// to fields that belong to the App Update API (i.e., not deploy-only fields).
// source_code_digest is not an API field: its change only asks manageLifecycle for a new
// deployment of the changed source files.
func hasAppChanges(entry *PlanEntry) bool {
	return entry.Changes.HasChangeExcept("source_code_path", "config", "git_source", "lifecycle", "lifecycle.started", "thumbnail", "source_code_digest")
}

// OverrideChangeDesc skips drift on the deploy-only fields (source_code_path, config,
// git_source) while the app has no active deployment. DoRead reads them only from the
// active deployment, so before the first deploy (or once a stop clears it) the remote
// side is empty and the diff is spurious; it applies on the next start (manageLifecycle).
// Outside a space it also skips a compute_type recreate when the only difference is
// between unset and PROVISIONED, which run on the same compute there.
func (*ResourceApp) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, remote *AppRemote) error {
	// Prefix(1) so a nested diff (e.g. config.command) matches its top-level field.
	switch path.Prefix(1).String() {
	case "source_code_path", "config", "git_source":
		// remote is nil when the app was deleted out of band. The planner creates it
		// then, so there is no drift to skip.
		if remote != nil && remote.ActiveDeployment == nil {
			change.Action = deployplan.Skip
			change.Reason = "no active deployment"
		}
	case "compute_type":
		// Outside a space an unset compute_type means PROVISIONED, and workspaces differ in what
		// they return: older ones drop the field, newer ones return the value the client set.
		// So adding or removing an explicit PROVISIONED, or a remote that omits it, leaves the
		// app on the same compute and is no change. In a space an unset compute_type is a micro
		// app, and the values compare as they are. A change already skipped keeps its reason,
		// such as remote_already_set, which records the config's value.
		if remote != nil && remote.Space == "" && change.Action == deployplan.Recreate &&
			computeTypeOrDefault(change.Old) == computeTypeOrDefault(change.New) &&
			computeTypeOrDefault(change.New) == computeTypeOrDefault(change.Remote) {
			change.Action = deployplan.Skip
			change.Reason = deployplan.ReasonBackendDefault
		}
	}
	return nil
}

// computeTypeOrDefault returns v, an app's compute_type in a plan change, with an unset
// value read as PROVISIONED, the default outside a space.
func computeTypeOrDefault(v any) any {
	if v == nil || v == apps.AppComputeType("") {
		return apps.AppComputeTypeProvisioned
	}
	return v
}

func isComputeStopped(app *apps.App) bool {
	return app.ComputeStatus == nil ||
		app.ComputeStatus.State == apps.ComputeStateStopped ||
		app.ComputeStatus.State == apps.ComputeStateError
}

// remoteIsStarted reads the compute started state from the plan entry's remote state.
func remoteIsStarted(entry *PlanEntry) bool {
	if entry.RemoteState == nil {
		return false
	}
	remote, ok := entry.RemoteState.(*AppRemote)
	if !ok || remote.Lifecycle == nil || remote.Lifecycle.Started == nil {
		return false
	}
	return *remote.Lifecycle.Started
}

// deploymentToAppConfig extracts an AppConfig from an active deployment.
// Returns nil if the deployment has no command or env vars.
func deploymentToAppConfig(d *apps.AppDeployment) *resources.AppConfig {
	if len(d.Command) == 0 && len(d.EnvVars) == 0 {
		return nil
	}
	config := &resources.AppConfig{
		Command: d.Command,
		Env:     nil,
	}
	if len(d.EnvVars) > 0 {
		config.Env = make([]resources.AppEnvVar, len(d.EnvVars))
		for i, ev := range d.EnvVars {
			config.Env[i] = resources.AppEnvVar{
				Name:      ev.Name,
				Value:     ev.Value,
				ValueFrom: ev.ValueFrom,
			}
		}
	}
	return config
}

func (r *ResourceApp) DoDelete(ctx context.Context, id string, _ *AppState) error {
	_, err := r.retryWhileComputeSettles(ctx, id, func() error {
		_, err := r.client.Apps.DeleteByName(ctx, id)
		return err
	})
	if errors.Is(err, errAppGoneWhileSettling) {
		return nil
	}
	return err
}

// computeUpdatingErrorMessages are the 400 BAD_REQUEST messages the Apps API returns for an
// update, delete or deployment while the compute is UPDATING or STARTING, as seen in cloud test
// runs:
//   - "Cannot update app X as its compute is in UPDATING state. App compute needs to be ACTIVE or STOPPED to update."
//     (or in STARTING state)
//   - "Cannot delete app X as it is not terminal with state UPDATING, and was updated less than 20 minutes ago. ..."
//     (or with state STARTING, as after a deploy whose wait for a new app failed)
//   - "Cannot deploy app X as it is not in RUNNING state: it is still starting. Please wait until it is RUNNING and try again."
//
// The DELETING variant of the delete message is left out: Status and deleteConfirmedGone
// handle a delete of a DELETING app, and waiting would not help.
var computeUpdatingErrorMessages = []string{
	"compute is in UPDATING state",
	"compute is in STARTING state",
	"not terminal with state UPDATING,",
	"not terminal with state STARTING,",
	"it is still starting",
}

func isComputeUpdatingError(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok || apiErr.StatusCode != http.StatusBadRequest {
		return false
	}
	return slices.ContainsFunc(computeUpdatingErrorMessages, func(m string) bool {
		return strings.Contains(apiErr.Message, m)
	})
}

// isAppDeleting reports whether the app is being deleted. It keeps its name until it is gone.
func isAppDeleting(app *apps.App) bool {
	return app.ComputeStatus != nil && app.ComputeStatus.State == apps.ComputeStateDeleting
}

// errAppGoneWhileSettling reports that the app disappeared while waiting for its compute.
var errAppGoneWhileSettling = errors.New("app is gone")

// computeSettleTimeout bounds one wait for the app compute to leave a transitional state.
const computeSettleTimeout = 20 * time.Minute

// retryWhileComputeSettles calls fn and, if the Apps API rejected it because the compute is
// UPDATING or STARTING (see computeUpdatingErrorMessages), waits for the compute to settle and
// calls fn again (see retry.With for the attempt limit and the pause between attempts). The
// compute can enter UPDATING on its own shortly after a create or update returned, and is still
// STARTING after a deploy whose wait for a new app failed. It returns the app as last read while
// waiting, or nil if it did not wait, so a caller can refresh what it knew about the compute state.
//
// If the wait itself fails, the error stays the API's 400 for callers that classify it (for
// example retry.IsTransient in apply.go), with the wait failure only in the text. If the app
// is gone, the error wraps errAppGoneWhileSettling and the 404.
func (r *ResourceApp) retryWhileComputeSettles(ctx context.Context, name string, fn func() error) (*apps.App, error) {
	var settled *apps.App
	var waitErr error
	_, err := retry.With(ctx, func(ctx context.Context, err error) bool {
		if !isComputeUpdatingError(err) {
			return false
		}
		log.Warnf(ctx, "%s", computeUpdatingRetryMessage(name))
		settled, waitErr = r.waitForComputeToSettle(ctx, name)
		return waitErr == nil
	}, func(context.Context) (struct{}, error) {
		return struct{}{}, fn()
	})
	if err != nil && waitErr != nil {
		if apierr.IsMissing(waitErr) {
			return nil, fmt.Errorf("%w: %w", errAppGoneWhileSettling, waitErr)
		}
		return nil, fmt.Errorf("%w (waiting for the app compute to settle failed: %s)", err, waitErr.Error())
	}
	return settled, err
}

// computeUpdatingRetryMessage is the warning logged before waiting for the compute, which is
// UPDATING or STARTING (see computeUpdatingErrorMessages). Like
// libs/retry, it says "retrying after" so that acceptance tests suppress it
// (SuppressLines.warn_retry): whether a cloud run hits the race is timing dependent.
func computeUpdatingRetryMessage(name string) string {
	return fmt.Sprintf("app %s compute is busy: retrying after it settles (waiting up to %s)", name, computeSettleTimeout)
}

// maxAppCreateRetriesAfterNotFound bounds how often DoCreate repeats a create that found the
// name taken while a read finds no app. A deleting app stays readable until its name is free
// (seen on AWS, 2026-12), so one repeat covers an app that went away between the two requests.
// If it keeps happening, the name is held by something the caller cannot read and waiting
// does not help: DoCreate returns the create's error.
const maxAppCreateRetriesAfterNotFound = 3

// appDeletingRetryMessage is the warning logged before waiting for an app that holds the name
// of the app to create and is being deleted. It says "retrying after" for the same reason as
// computeUpdatingRetryMessage.
func appDeletingRetryMessage(name string) string {
	return fmt.Sprintf("app %s is being deleted: retrying after it is gone (waiting up to %s)", name, computeSettleTimeout)
}

func isComputeTransitional(app *apps.App) bool {
	if app.ComputeStatus == nil {
		return false
	}
	switch app.ComputeStatus.State {
	case apps.ComputeStateUpdating, apps.ComputeStateStarting, apps.ComputeStateStopping:
		return true
	default:
		return false
	}
}

// waitForComputeToSettle polls the app until its compute leaves a transitional state. It polls
// again after a transient read error, see retry.Wait.
func (r *ResourceApp) waitForComputeToSettle(ctx context.Context, name string) (*apps.App, error) {
	return retry.Wait(ctx, computeSettleTimeout, "app "+name, func(ctx context.Context, timeout time.Duration, polled func(*apps.App)) (*apps.App, error) {
		return retry.Run(ctx, timeout, retry.Continues, func(ctx context.Context) (*apps.App, error) {
			app, err := r.client.Apps.GetByName(ctx, name)
			if err != nil {
				return nil, retries.Halt(err)
			}
			polled(app)
			if isComputeTransitional(app) {
				return nil, retries.Continues(fmt.Sprintf("app compute is %s", app.ComputeStatus.State))
			}
			return app, nil
		})
	}, nil)
}

// Status reports a DELETING app, which a delete treats as already deleted. The Apps DELETE is
// fire-and-forget: it returns success while the app sits in
// ComputeState=DELETING for up to ~20 minutes, and a GET during that window
// returns the app (not 404), so callers cannot rely on IsMissing. A second
// DELETE while DELETING is rejected with 400, so without this the delete/destroy
// path is not idempotent (acceptance/bundle/invariant/{delete,destroy}_idempotent).
// Consulted both at plan time (bundle_plan.go) and after a failed apply-time
// delete (apply.go deleteConfirmedGone), which covers saved-plan deploys where
// the app enters DELETING only after the plan was computed.
// A deploy that finds it DELETING creates it again, after the framework waits for the deletion.
func (*ResourceApp) Status(_ context.Context, remote *AppRemote) (ResourceStatus, error) {
	if isAppDeleting(&remote.App) {
		return StatusDeleting, nil
	}
	return StatusReady, nil
}

func (r *ResourceApp) waitAfterCreate(ctx context.Context, config *AppState) (*AppRemote, error) {
	remote, err := r.waitForApp(ctx, r.client, config.Name)
	if err != nil {
		return nil, err
	}
	alreadyStarted := remote.Lifecycle != nil && remote.Lifecycle.Started != nil && *remote.Lifecycle.Started
	if err := r.manageLifecycle(ctx, config.Name, config, alreadyStarted); err != nil {
		return nil, err
	}
	return remote, nil
}

// StateWithoutApply leaves the thumbnail out of the state bind and migrate record. The API can't
// return the image, so the plan can't tell whether the app already has the one from the config,
// and only a deploy that uploads it may record it. The next deploy then uploads it.
func (*ResourceApp) StateWithoutApply(state *AppState) *AppState {
	if state.Thumbnail == "" {
		return state
	}
	s := *state
	s.Thumbnail = ""
	return &s
}

// waitForApp waits for the app to reach the target state. The target state is either ACTIVE or STOPPED.
// Apps with no_compute set to true will reach the STOPPED state, otherwise they will reach the ACTIVE state.
// We can't use the default waiter from SDK because it only waits on ACTIVE state but we need also STOPPED state.
// Ideally this should be done in Go SDK but currently only ACTIVE is marked as terminal state
// so this would need to be addressed by Apps service team first in their proto.
func (r *ResourceApp) waitForApp(ctx context.Context, w *databricks.WorkspaceClient, name string) (*AppRemote, error) {
	app, err := retry.Run(ctx, -1, retry.Continues, func(ctx context.Context) (*apps.App, error) {
		app, err := w.Apps.GetByName(ctx, name)
		if err != nil {
			return nil, retries.Halt(err)
		}
		status := app.ComputeStatus.State
		statusMessage := app.ComputeStatus.Message
		switch status {
		case apps.ComputeStateActive, apps.ComputeStateStopped:
			return app, nil
		case apps.ComputeStateError:
			err := fmt.Errorf("failed to reach %s or %s, got %s: %s",
				apps.ComputeStateActive, apps.ComputeStateStopped, status, statusMessage)
			return nil, retries.Halt(err)
		default:
			return nil, retries.Continues(statusMessage)
		}
	})
	if err != nil {
		return nil, err
	}
	started := !isComputeStopped(app)
	remote := &AppRemote{
		App:       *app,
		Config:    nil,
		Lifecycle: &StateLifecycle{Started: &started},
	}
	if app.ActiveDeployment != nil {
		remote.SourceCodePath = app.DefaultSourceCodePath
		remote.GitSource = app.ActiveDeployment.GitSource
		remote.Config = deploymentToAppConfig(app.ActiveDeployment)
	}
	return remote, nil
}
