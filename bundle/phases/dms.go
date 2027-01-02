package phases

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/deployplan/plantext"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

// HistoryDecision is whether a command records deployment history. Err is set when the
// enrollment check failed or timed out: Records is then false, and the caller decides what an
// unknown answer means. Auto is set when the answer came from the workspace's enrollment rather
// than the bundle's or the environment's own setting.
type HistoryDecision struct {
	Records bool
	Auto    bool
	Err     error
}

// RecordsDeploymentHistory delivers whether this command records history: the bundle's own
// setting when it has one, otherwise the workspace's enrollment, asked in the background.
func RecordsDeploymentHistory(ctx context.Context, b *bundle.Bundle) <-chan HistoryDecision {
	var configured *bool
	if b.Config.Experimental != nil {
		configured = b.Config.Experimental.DeploymentHistory
	}
	if enabled, explicit := bundleenv.DeploymentHistoryChoice(ctx, configured); explicit {
		result := make(chan HistoryDecision, 1)
		result <- HistoryDecision{Records: enabled}
		return result
	}
	return checkAutoEnrollment(ctx, b.WorkspaceClient(ctx), enrollmentCheckTimeout)
}

// enrollmentCheckTimeout caps the wait for the enrollment answer, so a slow service cannot
// hold up a deploy, bind or unbind.
const enrollmentCheckTimeout = 5 * time.Second

// checkAutoEnrollment asks, in the background, whether the workspace records deployment history
// by default. A workspace the service does not serve reads as not enrolled; any other failure is
// reported for the caller to handle.
func checkAutoEnrollment(ctx context.Context, w *databricks.WorkspaceClient, timeout time.Duration) <-chan HistoryDecision {
	result := make(chan HistoryDecision, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		enrollments, err := dms.CheckEnrollments(ctx, w, dms.FeatureRecordHistoryAuto)
		if errors.Is(err, apierr.ErrPermissionDenied) || errors.Is(err, apierr.ErrNotFound) {
			// The service does not serve this workspace, or predates the API.
			log.Debugf(ctx, "Deployment history enrollment: %s", err)
			err = nil
		}
		result <- HistoryDecision{Records: enrollments[dms.FeatureRecordHistoryAuto], Auto: true, Err: err}
	}()
	return result
}

// stagedOperations lists the resources the plan will touch, for CreateVersion to stage an
// operation each. Skipped and undefined actions are left out: nothing is applied for them, so
// their operations would stay pending and the service would hold no state for them.
// State-only updates, including adoptions, still write state and must be staged.
func stagedOperations(plan *deployplan.Plan) ([]bundledeployments.StagedOperation, error) {
	actions := plan.GetActions()
	staged := make([]bundledeployments.StagedOperation, 0, len(actions))
	for _, action := range actions {
		if action.ActionType == deployplan.Skip || action.ActionType == deployplan.Undefined {
			continue
		}
		actionType, err := actionToSDK(action)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", action.ResourceKey, err)
		}
		staged = append(staged, bundledeployments.StagedOperation{
			ResourceKey: strings.TrimPrefix(action.ResourceKey, dms.StatePrefix),
			ActionType:  actionType,
		})
	}
	return staged, nil
}

// actionToSDK maps a deployplan action to the DMS action type a staged operation records.
// Only actions that mutate a resource are recordable; Skip and Undefined are rejected
// rather than silently coerced.
func actionToSDK(a deployplan.Action) (bundledeployments.OperationActionType, error) {
	switch a.ActionType {
	case deployplan.Create:
		return bundledeployments.OperationActionTypeOperationActionTypeCreate, nil
	case deployplan.Update:
		if a.ChangesID {
			return bundledeployments.OperationActionTypeOperationActionTypeUpdateWithId, nil
		}
		return bundledeployments.OperationActionTypeOperationActionTypeUpdate, nil
	case deployplan.Recreate:
		return bundledeployments.OperationActionTypeOperationActionTypeRecreate, nil
	case deployplan.Delete:
		return bundledeployments.OperationActionTypeOperationActionTypeDelete, nil
	default:
		return "", fmt.Errorf("cannot record operation: unsupported action %q", a.ActionType)
	}
}

// createOrUpdateDeployment creates the deployment on a first deploy, or updates the metadata this
// run changed; a failed update is only a warning. current is the record the service holds (nil before the first recorded deploy),
// diffed to mask the update down to what changed. Runs after approval, so a declined deploy leaves
// no deployment behind; a first deploy's new id is then stamped into the plan (StampDeploymentID).
func createOrUpdateDeployment(ctx context.Context, b *bundle.Bundle, current *bundledeployments.Deployment) error {
	db := &b.DeploymentBundle
	w := b.WorkspaceClient(ctx)
	metadata, err := deploymentMetadata(b)
	if err != nil {
		return fmt.Errorf("failed to compute deployment metadata: %w", err)
	}
	deploymentID := db.StateDB.DeploymentID
	if deploymentID == "" {
		deploymentID, err = createDeployment(ctx, b, metadata)
		if err != nil {
			return err
		}
		db.StateDB.DeploymentID = deploymentID
	} else if mask := metadata.StaleFields(current); mask != "" {
		_, err := retry.With(ctx, retry.IsTransient, func(context.Context) (*bundledeployments.Deployment, error) {
			return w.BundleDeployments.UpdateDeployment(ctx, bundledeployments.UpdateDeploymentRequest{
				Name:       dms.DeploymentName(deploymentID),
				Deployment: dms.DeploymentUpdate(metadata, mask),
				UpdateMask: fieldmask.FieldMask{Paths: strings.Split(mask, ",")},
			})
		})
		// The update only refreshes descriptive metadata. Failing on it would leave the deploy with
		// no version, or with DMS state no deploy at all, for as long as the service rejects it.
		if err != nil {
			log.Warnf(ctx, "Could not update the deployment's metadata (%s); the deploy continues, but the deployment record keeps the previous values and a later deploy retries the update: %s", mask, err)
		}
	}

	// A first deploy had no deployment to read at startup, so its id enters the history here.
	bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
		b.Config.Bundle.Deployment.DeploymentID = deploymentID
	})
	return nil
}

// recoverCreatedDeployment returns the id of the deployment a failed CreateDeployment may still
// have made, or "" if there is none. The server can apply the create and then lose the response
// (an HTTP/2 stream reset while the body is read, or a 504 the SDK retries into ALREADY_EXISTS).
// Without the id the deploy would write its resources without it, and the next plan, which finds
// the deployment, would report them as changed. A create that was rejected leaves no node, so the
// lookup runs after any error. Only a deployment with no versions is taken: one with versions
// existed before this run, and its version chain is not ours to continue.
//
// pause is the pause between the attempts of the lookup's reads, the create's own pause.
func recoverCreatedDeployment(ctx context.Context, b *bundle.Bundle, createErr error, pause time.Duration) string {
	id, deployment, err := dms.FetchDeploymentWithPause(ctx, b.WorkspaceClient(ctx), b.Config.Workspace.StatePath, pause)
	if err != nil {
		log.Debugf(ctx, "Could not look up the deployment after a failed create: %s", err)
		return ""
	}
	if id == "" || deployment.LastVersionId != "" {
		return ""
	}
	log.Debugf(ctx, "Deployment create failed (%s), but the deployment %s exists; using it", createErr, id)
	return id
}

// deleteDeployment deletes the deployment record. A retry that finds it missing succeeds: the
// earlier attempt may have deleted it before its response was lost.
func deleteDeployment(ctx context.Context, w *databricks.WorkspaceClient, deploymentID string) error {
	return retry.Delete(ctx, apierr.IsMissing, func(ctx context.Context) error {
		return w.BundleDeployments.DeleteDeployment(ctx, bundledeployments.DeleteDeploymentRequest{Name: dms.DeploymentName(deploymentID)})
	})
}

// prepareDeploymentHistory creates history metadata and a version after approval.
func prepareDeploymentHistory(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, current *bundledeployments.Deployment) error {
	firstDeploy := b.DeploymentBundle.StateDB.DeploymentID == ""
	if err := createOrUpdateDeployment(ctx, b, current); err != nil {
		return err
	}
	if firstDeploy {
		if err := b.DeploymentBundle.StampDeploymentIdForFirstVersion(b.DeploymentBundle.StateDB.DeploymentID); err != nil {
			return err
		}
	}
	staged, err := stagedOperations(plan)
	if err != nil {
		return err
	}
	if len(staged) == 0 {
		return nil
	}
	if err := startVersion(ctx, b, dms.VersionTypeDeploy, staged); err != nil {
		return err
	}
	logDeploymentVersion(ctx, b)
	// Best effort: the service rejects the call while recording changes is turned off, and an
	// older one lacks it, so the deploy goes on without them.
	if err := recordPlanEntries(ctx, b, plan); err != nil {
		log.Debugf(ctx, "Not recording the planned changes of this deployment: %s", err)
	}
	return nil
}

// recordPlanEntries sends the new version the field changes of each resource it updates or
// recreates, so the history shows what each deployment changed.
func recordPlanEntries(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) error {
	changed, err := planEntryChanges(plan)
	if err != nil {
		return err
	}
	db := &b.DeploymentBundle
	bestEffortCtx, cancel := dms.BestEffortContext(ctx)
	defer cancel()
	return dms.RecordPlanEntries(bestEffortCtx, b.WorkspaceClient(ctx), dms.VersionName(db.StateDB.DeploymentID, db.StateDB.VersionID), changed)
}

// planEntryChanges lists, for each resource that deploy updates or recreates in the workspace,
// the changes it applies, with their old and new values as "bundle plan" prints them. A field
// whose old and new values are the same changed only in the workspace and is left out, and so is
// a resource with no field left. Secrets and secret scopes are left out whole: the service takes
// no values for them, and the plan holds a secret's plaintext.
func planEntryChanges(plan *deployplan.Plan) ([]dms.ResourceChanges, error) {
	var changed []dms.ResourceChanges
	for _, action := range plan.GetActions() {
		entry := plan.Plan[action.ResourceKey]
		key := strings.TrimPrefix(action.ResourceKey, dms.StatePrefix)
		group, _, _ := strings.Cut(key, ".")
		if (entry.Action != deployplan.Update && entry.Action != deployplan.Recreate) || entry.IsStateOnly() || group == "secrets" || group == "secret_scopes" {
			continue
		}
		values, err := plantext.EntryValues(entry)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", action.ResourceKey, err)
		}
		var changes []dms.FieldChange
		for _, v := range values {
			if v.Unchanged {
				continue
			}
			changes = append(changes, dms.FieldChange{
				Path:          v.Path,
				Action:        fieldChangeAction(entry.Changes[v.Path]),
				OldValue:      v.Old,
				NewValue:      v.New,
				ValuesOmitted: v.Hidden,
			})
		}
		if len(changes) > 0 {
			changed = append(changed, dms.ResourceChanges{Key: key, Changes: changes})
		}
	}
	return changed, nil
}

func fieldChangeAction(change *deployplan.ChangeDesc) dms.FieldChangeAction {
	switch {
	case change.Action == deployplan.Recreate:
		return dms.FieldChangeRecreate
	case change.ChangesID:
		return dms.FieldChangeUpdateWithID
	default:
		return dms.FieldChangeUpdate
	}
}

// prepareDestroyHistory records the approved destroy without changing its state source.
func prepareDestroyHistory(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) error {
	if !b.DeploymentBundle.StateDB.IsDeploymentMetadataService() && b.DeploymentBundle.StateDB.DeploymentID == "" {
		if err := createOrUpdateDeployment(ctx, b, nil); err != nil {
			return err
		}
	}
	staged, err := stagedOperations(plan)
	if err != nil {
		return err
	}
	return startVersion(ctx, b, dms.VersionTypeDestroy, staged)
}

// startVersion opens a history version after approval. File-backed history skips empty versions;
// DMS-only destroy retains its existing behavior. A declined deploy never claims a version.
// A no-op when the bundle does not record deployment history.
func startVersion(ctx context.Context, b *bundle.Bundle, versionType dms.VersionType, staged []bundledeployments.StagedOperation) error {
	db := &b.DeploymentBundle
	if !db.StateDB.RecordsHistory() {
		return nil
	}
	if len(staged) == 0 && !db.StateDB.IsDeploymentMetadataService() {
		return nil
	}
	deploymentID := db.StateDB.DeploymentID
	// This run's version follows the one the state is anchored to, which is empty for the first.
	// InitializeOperationBuffer moves the anchor below, so callers afterwards read the created
	// version straight off the state.
	previous := db.StateDB.VersionID
	versionID := max(previous, db.StateDB.Data.Serial) + 1
	previousVersionID := ""
	if previous > 0 {
		previousVersionID = strconv.Itoa(previous)
	}

	// Links a deploy's version to the auto-deploy attempt that ran it, passed through as is for the
	// service to validate. Auto-deploy only runs bundle deploy, so destroys don't record it.
	var attempt string
	if versionType == dms.VersionTypeDeploy {
		attempt, _ = bundleenv.AutoDeployAttempt(ctx)
	}
	version, err := createHistoryVersion(ctx, b, deploymentID, versionID, previousVersionID, versionType, attempt, staged)
	if err != nil {
		return err
	}
	log.Infof(ctx, "Created deployment version: deployment=%s version=%s", deploymentID, version.VersionId)

	db.StateDB.InitializeOperationBuffer(ctx, deploymentID, versionID, len(staged))
	return nil
}

// createDeployment registers the deployment under the bundle's state path and returns its id,
// which is the workspace node the server makes there. A create whose response was lost may still
// have created it, so a failed create looks the deployment up, and repeats the create while the
// lookup finds none and the error was transient.
func createDeployment(ctx context.Context, b *bundle.Bundle, metadata dms.Metadata) (string, error) {
	dep := metadata.Deployment()
	dep.InitialParentPath = dms.CleanPath(b.Config.Workspace.StatePath)
	// When deployment history is not authoritative, a failed create only turns history off for this
	// command with a warning, so a long pause, in the create's retries or in the lookup after each
	// failed create, would hold the deploy lock for nothing.
	pause := retry.DefaultInterval
	if !b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
		pause = dms.BestEffortRetryPause
	}
	deploymentID, err := retry.WithPause(ctx, pause, retry.IsTransientRead, func(context.Context) (string, error) {
		created, err := b.WorkspaceClient(ctx).BundleDeployments.CreateDeployment(ctx, bundledeployments.CreateDeploymentRequest{Deployment: dep})
		if err != nil {
			if deploymentID := recoverCreatedDeployment(ctx, b, err, pause); deploymentID != "" {
				return deploymentID, nil
			}
			return "", err
		}
		return dms.DeploymentIDFromName(created.Name)
	})
	if err != nil {
		return "", fmt.Errorf("failed to create deployment: %w", err)
	}
	return deploymentID, nil
}

// createHistoryVersion claims versionID under the deployment with the given staged operations.
// The server rejects this unless the version number exceeds last_version_id and
// previous_version_id matches it, which is what makes claiming the number up front
// safe: a run that took it in the meantime is reported, not overwritten.
func createHistoryVersion(ctx context.Context, b *bundle.Bundle, deploymentID string, versionID int, previousVersionID string, versionType dms.VersionType, attempt string, staged []bundledeployments.StagedOperation) (*bundledeployments.Version, error) {
	var gitInfo *bundledeployments.GitInfo
	if git := b.Config.Bundle.Git; git.Branch != "" || git.Commit != "" || git.OriginURL != "" {
		gitInfo = &bundledeployments.GitInfo{
			Branch:    git.Branch,
			Commit:    git.Commit,
			OriginUrl: git.OriginURL,
		}
	}
	w := b.WorkspaceClient(ctx)
	req := bundledeployments.CreateVersionRequest{
		Parent:    dms.DeploymentName(deploymentID),
		VersionId: strconv.Itoa(versionID),
		Version: bundledeployments.Version{
			CliVersion:        build.GetInfo().Version,
			VersionType:       versionType,
			PreviousVersionId: previousVersionID,
			GitInfo:           gitInfo,
			Operations:        staged,
			Source:            autoDeploySource(attempt),
		},
	}
	// A transient server or transport error (a 504, a response cut short) leaves open whether
	// that attempt was applied.
	mayHaveApplied := false
	// A version created before this run first sent the create is not this run's.
	firstAttempt := time.Now()
	version, err := retry.With(ctx, retry.IsTransient, func(context.Context) (*bundledeployments.Version, error) {
		version, err := w.BundleDeployments.CreateVersion(ctx, req)
		mayHaveApplied = mayHaveApplied || retry.IsTransientRead(ctx, err)
		return version, err
	})
	if err != nil {
		// Without the deploy lock (development mode, lock disabled, --force-lock), a concurrent run
		// may have claimed versionID with the same fields; a plain rejection is then the race the
		// version claim exists to report, so only a lost response is worth looking up.
		if mayHaveApplied || holdsDeployLock(ctx, b) {
			if version := recoverCreatedVersion(ctx, w, deploymentID, versionID, req.Version, firstAttempt, err); version != nil {
				return version, nil
			}
		}
		return nil, fmt.Errorf("failed to create deployment version: %w", err)
	}
	return version, nil
}

// holdsDeployLock reports whether this run holds the deploy lock without having forced it, so no
// other run of the bundle can be creating versions under the deployment. It reads the lock back,
// since another run may have forced it away since this run took it.
func holdsDeployLock(ctx context.Context, b *bundle.Bundle) bool {
	if b.Locker == nil || !b.Locker.Active || config.IsExplicitlyEnabled(b.Config.Bundle.Deployment.Lock.Force) {
		return false
	}
	if err := b.Locker.AssertLockHeld(ctx); err != nil {
		log.Debugf(ctx, "Not recovering the deployment version: %s", err)
		return false
	}
	return true
}

// recoverCreatedVersion returns the version a failed CreateVersion may still have made, or nil.
// As with CreateDeployment, the server can apply the create and lose the response; the retry is
// then rejected because versionID is taken. The deploy lock, or an attempt of this run that may
// have been applied, makes an in-progress version at versionID that continues the same chain the
// one this run sent. Under the lock the lookup runs after any error, since the SDK retries a reset
// connection without saying so.
//
// The lock alone does not rule out a version another run left behind: one that created versionID
// and failed to complete it, or an earlier command whose create landed after it gave up. Those
// were created before firstAttempt, or stage a different plan, so both are checked. Another
// auto-deploy attempt can pass both, so the version must also record this run's attempt, or none
// when this run has none. A client clock
// ahead of the server's makes the time check reject this run's own version, which reports the
// create error as before. One behind it can let through another run's version created just before
// firstAttempt; the plan check still rejects that version unless it stages the same plan.
func recoverCreatedVersion(ctx context.Context, w *databricks.WorkspaceClient, deploymentID string, versionID int, sent bundledeployments.Version, firstAttempt time.Time, createErr error) *bundledeployments.Version {
	name := dms.VersionName(deploymentID, versionID)
	version, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*bundledeployments.Version, error) {
		return w.BundleDeployments.GetVersion(ctx, bundledeployments.GetVersionRequest{Name: name})
	})
	if err != nil {
		log.Debugf(ctx, "Could not look up the deployment version after a failed create: %s", err)
		return nil
	}
	if version.Status != bundledeployments.VersionStatusVersionStatusInProgress ||
		version.PreviousVersionId != sent.PreviousVersionId ||
		version.VersionType != sent.VersionType ||
		version.CliVersion != sent.CliVersion ||
		sourceAttempt(version.Source) != sourceAttempt(sent.Source) {
		return nil
	}
	if version.CreateTime.AsTime().Before(firstAttempt) {
		log.Debugf(ctx, "Not using deployment version %d: it was created before this run first sent the create", versionID)
		return nil
	}
	// GetVersion never returns the staged operations; they are read back as operations.
	operations, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) ([]bundledeployments.Operation, error) {
		return w.BundleDeployments.ListOperationsAll(ctx, bundledeployments.ListOperationsRequest{Parent: name})
	})
	if err != nil {
		log.Debugf(ctx, "Could not list the operations of deployment version %d after a failed create: %s", versionID, err)
		return nil
	}
	if !stagesSameOperations(sent.Operations, operations) {
		log.Debugf(ctx, "Not using deployment version %d: it stages other operations than this run sent", versionID)
		return nil
	}
	log.Debugf(ctx, "Deployment version create failed (%s), but version %d exists; using it", createErr, versionID)
	return version
}

// stagesSameOperations reports whether operations are the ones staged: the same resources with
// the same actions.
func stagesSameOperations(staged []bundledeployments.StagedOperation, operations []bundledeployments.Operation) bool {
	if len(staged) != len(operations) {
		return false
	}
	actions := make(map[string]bundledeployments.OperationActionType, len(staged))
	for _, op := range staged {
		actions[op.ResourceKey] = op.ActionType
	}
	for _, op := range operations {
		action, ok := actions[op.ResourceKey]
		if !ok || action != op.ActionType {
			return false
		}
	}
	return true
}

// logDeploymentVersion logs the deployment version URL. Workspace ID is omitted
// so the page stays clickable in a terminal and redirects correctly without it.
func logDeploymentVersion(ctx context.Context, b *bundle.Bundle) {
	deploymentID := b.DeploymentBundle.StateDB.DeploymentID
	version := b.DeploymentBundle.StateDB.VersionID
	if version == 0 {
		return
	}

	baseURL, err := url.Parse(b.WorkspaceClient(ctx).Config.CanonicalHostName())
	if err != nil {
		// Only the link is lost, so report the version without it rather than failing
		// a deploy over it.
		log.Debugf(ctx, "Not linking to the recorded deployment: %s", err)
		cmdio.LogString(ctx, fmt.Sprintf("Current Deployment Version: %s version %d", deploymentID, version))
		return
	}

	cmdio.LogString(ctx, "Current Deployment Version: "+workspaceurls.DeploymentURL(*baseURL, deploymentID, version))
}

// deploymentMetadataForBind describes the bundle and workspace without deployed file metadata.
// Bind uses it only to create a deployment: updating an existing one with it would clear file_path.
func deploymentMetadataForBind(b *bundle.Bundle) dms.Metadata {
	p := dms.Metadata{
		DisplayName: b.Config.Bundle.Name,
		TargetName:  b.Config.Bundle.Target,
		Mode:        deploymentModeToSDK(b.Config.Bundle.Mode),
		Workspace: &bundledeployments.WorkspaceInfo{
			RootPath: b.Config.Workspace.RootPath,
		},
	}
	// Only a deploy from a Databricks Git folder has one; a local worktree does not.
	// bundle_root_path is relative to it, so the service requires both or neither.
	if b.WorktreeRoot != nil && strings.HasPrefix(b.WorktreeRoot.Native(), "/Workspace/") {
		p.Workspace.GitFolderPath = b.WorktreeRoot.Native()
		p.Workspace.BundleRootPath = b.Config.Bundle.Git.BundleRootPath
	}
	return p
}

// deploymentMetadata describes the bundle this deploy came from and where it
// landed, mirroring what bundle/deploy/metadata computes for the metadata file.
func deploymentMetadata(b *bundle.Bundle) (dms.Metadata, error) {
	p := deploymentMetadataForBind(b)
	ws := p.Workspace
	ws.FilePath = b.Config.Workspace.FilePath
	// With an immutable folder, file_path is a reference to the snapshot, which only
	// resolves once the snapshot is uploaded. Its path is already known from the staged zip.
	if b.IsImmutableFolder() {
		snapshot, ok := b.Config.Resources.Snapshots[resources.SnapshotResourceKey]
		if !ok {
			return dms.Metadata{}, fmt.Errorf("no %s in the bundle", resources.SnapshotKey)
		}
		ws.FilePath = path.Join(snapshot.FullPath(), "files")
	}
	// In a source-linked deployment files are not copied, so resources read them
	// from the sync root instead of file_path (see bundle/deploy/metadata.Compute).
	if b.IsSourceLinkedDeployment() {
		ws.FilePath = b.SyncRootPath
		ws.SourceLinked = true
	}
	return p, nil
}

// deploymentModeToSDK maps the bundle target's mode to the DMS enum. An unset mode
// maps to empty, which the service reads as "not reported".
func deploymentModeToSDK(mode config.Mode) bundledeployments.DeploymentMode {
	switch mode {
	case config.Development:
		return bundledeployments.DeploymentModeDeploymentModeDevelopment
	case config.Production:
		return bundledeployments.DeploymentModeDeploymentModeProduction
	default:
		return ""
	}
}

// autoDeploySource marks a version as run by the auto-deploy attempt, or returns nil for other runs,
// which the CLI does not classify. The service rejects an attempt under any other kind.
func autoDeploySource(attempt string) *bundledeployments.VersionSource {
	if attempt == "" {
		return nil
	}
	return &bundledeployments.VersionSource{
		Kind:              bundledeployments.VersionSourceKindVersionSourceKindAutoDeploy,
		AutoDeployAttempt: attempt,
	}
}

func sourceAttempt(source *bundledeployments.VersionSource) string {
	if source == nil {
		return ""
	}
	return source.AutoDeployAttempt
}
