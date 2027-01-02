package utils

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/deploy"
	"github.com/databricks/cli/bundle/deploy/metadata"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/scripts"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynref"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

type ProcessOptions struct {
	// If true, do not call logdiag.InitContext(); will panic if logdiag context is not initialized
	SkipInitContext bool

	// Function to call after bundle is loaded but before phases.Initialize() is called
	InitFunc func(b *bundle.Bundle)

	// If true, phases.Initialize() is not called
	SkipInitialize bool

	// If true, call PopulateLocations()
	IncludeLocations bool

	// If true, call PopulateReferences()
	IncludeReferences bool

	// Function to call after phases.Initialize()
	PostInitFunc func(context context.Context, b *bundle.Bundle) error

	// If true, a PostInitFunc error exits 2 like a validation error.
	PostInitFuncIsValidation bool

	// If true, call PullResourcesState() to read state
	ReadState bool

	// AlwaysPull parameter to PullResourcesState()
	// Implies ReadState
	AlwaysPull bool

	// If true, on_file_change triggers are not fingerprinted: for commands that only read the
	// deployment, which would otherwise fail on a watched file they cannot read.
	SkipFileTriggers bool

	// If true, calls statemgmt.Load() to read the state and update resources with IDs; also resolves
	// ${resources.*} references for display (ResolveResourceReferencesForDisplay).
	// Implies ReadState
	InitIDs bool

	// if true, pass ErrorOnEmptyState to statemgmt.Load
	// Implies ReadState
	ErrorOnEmptyState bool

	// EmptyStateFunc is called with ErrorOnEmptyState when the deployment state is empty,
	// before the generic "not yet deployed" error. It returns a more specific error
	// (for example, that the requested key is not defined in config), or nil to keep
	// the generic one.
	EmptyStateFunc func(ctx context.Context, b *bundle.Bundle) error

	// If true, configure outputHandler for phases.Deploy
	Verbose bool

	// If true, call corresponding phase:
	FastValidate    bool
	Validate        bool
	Build           bool
	PreDeployChecks bool
	Deploy          bool

	// If true, FastValidate runs validate.FastValidateForMigration instead of validate.FastValidate.
	FastValidateForMigration bool

	// Path to pre-computed plan JSON file (direct engine only).
	// When set, skips Build and PreDeployChecks phases (except the deployment state
	// pull), and loads the plan from the file instead of calculating it. Artifact
	// uploads are handled directly inside Deploy by reading the remote paths from
	// the plan's new_state and finding the matching local files.
	ReadPlanPath string

	// PostStateFunc is called at the end of ProcessBundleRet, within the state lifecycle scope
	// (after state is opened and IDs loaded, before deferred Finalize).
	PostStateFunc func(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) error

	// Indicate whether the bundle operation originates from the pipelines CLI
	IsPipelinesCLI bool
}

// worthRetrying reports whether err is a server error, a 408 or 429, or a network failure that
// outlasted the SDK's retries.
func worthRetrying(ctx context.Context, err error) bool {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode >= http.StatusInternalServerError ||
			apiErr.StatusCode == http.StatusTooManyRequests ||
			apiErr.StatusCode == http.StatusRequestTimeout
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return true
	}
	return retry.IsTransientRead(ctx, err)
}

func ProcessBundle(cmd *cobra.Command, opts ProcessOptions) (*bundle.Bundle, error) {
	b, _, err := ProcessBundleRet(cmd, opts)
	return b, err
}

// validateSelectedResources rejects a --select selector that names no resource in
// config or state. Deletion targets live only in state, so it must run after the
// state is open; ResolveSelectors collapses the config/state key overlap.
func validateSelectedResources(ctx context.Context, b *bundle.Bundle) error {
	_, err := resolveSelectedResources(ctx, b)
	return err
}

// resolveSelectedResources resolves --select against config and state, like
// validateSelectedResources, and returns the resource keys it selects.
func resolveSelectedResources(ctx context.Context, b *bundle.Bundle) ([]string, error) {
	var keys []string
	for _, group := range b.Config.Resources.AllResources() {
		for name := range group.Resources {
			keys = append(keys, "resources."+group.Description.PluralName+"."+name)
		}
	}
	for key := range b.DeploymentBundle.ExportState(ctx) {
		keys = append(keys, key)
	}
	return deployplan.ResolveSelectors(slices.Values(keys), b.Select)
}

func ProcessBundleRet(cmd *cobra.Command, opts ProcessOptions) (b *bundle.Bundle, stateDesc *statemgmt.StateDesc, retErr error) {
	var err error
	ctx := cmd.Context()
	if opts.SkipInitContext {
		if !logdiag.IsSetup(ctx) {
			panic("SkipInitContext=true but InitContext was not called")
		}
	} else {
		ctx = logdiag.InitContext(ctx)
		cmd.SetContext(ctx)
	}

	validating := true
	defer func() {
		if !validating || retErr == nil {
			return
		}
		// Any terminal error means the config must change, even next to a retryable one.
		// When errors were logged, retErr is only the already-printed sentinel.
		errs := []error{retErr}
		if logdiag.HasError(ctx) {
			errs = logdiag.ErrorCauses(ctx)
		}
		if !slices.ContainsFunc(errs, func(err error) bool { return !worthRetrying(ctx, err) }) {
			return
		}
		retErr = &root.ExitStatusError{Status: 2, Err: retErr}
	}()

	shouldReadState := opts.ReadState || opts.AlwaysPull || opts.InitIDs || opts.ErrorOnEmptyState || opts.PreDeployChecks || opts.Deploy || opts.ReadPlanPath != ""

	// needsState is narrower than shouldReadState: it drops the pull-only flags
	// (ReadState, AlwaysPull) so read-only consumers like "bundle debug states" pull
	// and display the state without triggering a migration, and adds PostStateFunc for
	// commands that operate on the state (destroy, run). It gates migrating and opening
	// the direct state.
	needsState := opts.InitIDs || opts.ErrorOnEmptyState || opts.Deploy || opts.ReadPlanPath != "" || opts.PreDeployChecks || opts.PostStateFunc != nil

	// Load bundle config and apply target
	b = root.MustConfigureBundle(cmd)

	// The pending identity/me measurement, assigned once the deploy reaches the
	// lineage-tagged context and read by the defer below. The call sends its one
	// key within its own five-second context, so the receive cannot block past
	// that.
	var identityMe <-chan string

	// Log deploy telemetry on all exit paths. This is a defer to ensure
	// telemetry is logged even when the deploy command fails, for both
	// diagnostic errors and regular Go errors.
	if opts.Deploy {
		defer func() {
			if b == nil {
				return
			}
			errMsg := logdiag.GetFirstErrorSummary(ctx)
			if errMsg == "" && retErr != nil && !errors.Is(retErr, root.ErrAlreadyPrinted) {
				errMsg = retErr.Error()
			}
			if identityMe != nil {
				if key := <-identityMe; key != "" {
					b.Metrics.SetBoolValue(key, true)
				}
			}
			phases.LogDeployTelemetry(ctx, b, errMsg)
		}()
	}

	if logdiag.HasError(ctx) {
		return b, nil, root.ErrAlreadyPrinted
	}

	variables, err := cmd.Flags().GetStringSlice("var")
	if err != nil {
		logdiag.LogDiag(ctx, diag.FromErr(err)[0])
		return b, nil, err
	}

	// Initialize variables by assigning them values passed as command line flags
	configureVariables(cmd, b, variables)

	if b == nil || logdiag.HasError(ctx) {
		return b, nil, root.ErrAlreadyPrinted
	}
	ctx = cmd.Context()

	if opts.InitFunc != nil {
		bundle.ApplyFuncContext(ctx, b, func(context.Context, *bundle.Bundle) { opts.InitFunc(b) })
	}

	// InitFunc is where -q is applied, so the quiet context can only be derived
	// afterwards. Progress messages are emitted from mutators that receive only a
	// context, not the bundle, so the level has to travel on the context too.
	if b != nil && b.SuppressProgress() {
		ctx = cmdio.WithQuiet(ctx)
		cmd.SetContext(ctx)
	}

	// Reject an invalid or removed DATABRICKS_BUNDLE_ENGINE before initialization, so
	// the removal error comes before any initialize-time validation (such as
	// validate.TFOnlyReferences). A terraform bundle.engine is reported during
	// initialization by validate.ValidateEngine, with its location.
	if b.Config.Bundle.Engine == engine.EngineNotSet {
		if err := ValidateEngineSetting(ctx, b); err != nil {
			return b, nil, err
		}
	}

	// Initialization resolves variable references, so note them before it runs.
	var references dynref.Snapshot
	if opts.IncludeReferences {
		references = dynref.NewSnapshot(b.Config.Value())
	}

	if !opts.SkipInitialize {
		t0 := time.Now()
		phases.Initialize(ctx, b)
		b.Metrics.ExecutionTimes = append(b.Metrics.ExecutionTimes, protos.IntMapEntry{
			Key:   "phases.Initialize",
			Value: time.Since(t0).Milliseconds(),
		})
		// not checking error right away here, add locations first
	}

	if b != nil {
		// Include location information in the output if the flag is set.
		if opts.IncludeLocations {
			bundle.ApplyContext(ctx, b, mutator.PopulateLocations())
		}

		// Include reference information in the output if the flag is set.
		if opts.IncludeReferences {
			bundle.ApplyContext(ctx, b, mutator.PopulateReferences(references))
		}
	}

	if logdiag.HasError(ctx) {
		return b, nil, root.ErrAlreadyPrinted
	}

	if opts.PostInitFunc != nil {
		validating = opts.PostInitFuncIsValidation
		err := opts.PostInitFunc(ctx, b)
		if err != nil {
			return b, nil, err
		}
		validating = true
	}

	// An invalid or removed DATABRICKS_BUNDLE_ENGINE was already rejected before
	// initialization and a bad bundle.engine by validate.ValidateEngine, so this
	// only fails for commands that skip initialization (bundle run -- <cmd>) with
	// a bad bundle.engine.
	if err := ValidateEngineSetting(ctx, b); err != nil {
		return b, nil, err
	}

	// Record the engine up front so deploy telemetry reports it even when
	// the deploy fails before the state is pulled (e.g. PullResourcesState itself
	// errors). Refined to the state's engine below once it is known; the two differ
	// only mid-migration, when the deploy runs on the existing state's engine.
	b.Metrics.StateEngine = engine.EngineDirect

	// The current deployment read from the service (nil, id "" if there is none yet). Used for the
	// metadata diff and to reject a saved plan that predates the deployment's recorded version.
	var dmsDeployment *bundledeployments.Deployment
	var dmsDeploymentID string

	// Whether a deploy or plan records history. An enrollment check with the service runs in the
	// background until the state mode is chosen below.
	var recordsHistory <-chan phases.HistoryDecision

	// Deploy pulls state between initialization and the shared validation checks.
	validating = false
	if shouldReadState {
		// PullResourcesState depends on stateFiler which needs b.Config.Workspace.StatePath which is set in phases.Initialize
		stateDesc = statemgmt.PullResourcesState(ctx, b, statemgmt.AlwaysPull(opts.AlwaysPull))
		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}

		b.MigratingToDirect = !stateDesc.Engine.IsDirect()

		ctx = WithLineage(ctx, stateDesc)
		cmd.SetContext(ctx)

		// Start the background requests only once ctx carries the lineage: the SDK's
		// user agent appends into a slice shared by contexts derived from the same
		// parent, so a request made in the background on the earlier ctx can
		// overwrite the lineage entry and drop it from every later request of this
		// command. A DMS-only state always records history, so it needs no check.
		if (opts.Deploy || opts.PreDeployChecks) && !stateDesc.IsDMS() {
			recordsHistory = phases.RecordsDeploymentHistory(ctx, b)
		}

		// The measurement covers the deploy's own read of the current user, so a
		// read served from the cache starts none.
		if opts.Deploy && b.CurrentUserReadFromSCIM {
			identityMe = phases.StartIdentityMeShadow(ctx, b.WorkspaceClient(ctx))
		}

		// Record the engine the resolved state uses now, so deploy telemetry reports
		// it even when the deploy fails or is canceled before deployCore runs.
		b.Metrics.StateEngine = stateDesc.Engine.ThisOrDefault()
	}

	// --plan applies a precomputed plan, so it skips Build and PreDeployChecks (it still
	// pulls the deployment state, see below); a plain deploy builds and runs the
	// predeploy checks. These only flip opts (no state access),
	// so they run before phases.Build; the plan file itself is loaded during state
	// resolution after the build, once the engine is known and the state is open.
	if opts.ReadPlanPath != "" {
		opts.Build = false
		opts.PreDeployChecks = false
	} else if opts.Deploy {
		opts.Build = true
		opts.PreDeployChecks = true
	}

	validating = true
	if opts.FastValidate {
		t1 := time.Now()
		fastValidate := validate.FastValidate()
		if opts.FastValidateForMigration {
			fastValidate = validate.FastValidateForMigration()
		}
		bundle.ApplyContext(ctx, b, fastValidate)
		b.Metrics.ExecutionTimes = append(b.Metrics.ExecutionTimes, protos.IntMapEntry{
			Key:   "validate.FastValidate",
			Value: time.Since(t1).Milliseconds(),
		})

		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}

		// Pipeline CLI only validation.
		if opts.IsPipelinesCLI {
			rejectDefinitions(ctx, b)
			if logdiag.HasError(ctx) {
				return b, stateDesc, root.ErrAlreadyPrinted
			}
		}
	}

	if opts.Validate {
		validate.Validate(ctx, b)
		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	}

	validating = false
	var libs phases.LibLocationMap

	if opts.Build {
		t2 := time.Now()
		libs = phases.Build(ctx, b)
		b.Metrics.ExecutionTimes = append(b.Metrics.ExecutionTimes, protos.IntMapEntry{
			Key:   "phases.Build",
			Value: time.Since(t2).Milliseconds(),
		})

		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	}

	// Resolve the deployment state after phases.Build, in one place, so the order reads
	// build → migrate → open → (plan/deploy). Running the migration after the build lets
	// its conversion and plan check see library and ${artifacts.*} references resolved by
	// the build, and record resolved remote paths in the migrated state. Commands without
	// a build phase (destroy, summary, ...) reach here with the build skipped, so migration
	// and state opening still happen in this single block.
	var plan *deployplan.Plan
	if shouldReadState {
		// Migrate a Terraform state to the direct engine: the direct engine is the only engine,
		// so when the existing state still uses Terraform, convert it so the run proceeds on the
		// direct engine. Migrate is in-memory and reversible - nothing is written or pushed - so
		// plan, run, and a declined deploy just drop it; deploy makes it durable by calling
		// CommitMigration after approval, destroy as part of its teardown. The Terraform engine
		// was removed in v1.20.0, so a migration failure is fatal - there is no engine to fall
		// back to. Read-only commands that do not need state keep reading the Terraform state.
		if b.MigratingToDirect && needsState {
			if err := migrateTerraformToDirect(ctx, b, stateDesc); err != nil {
				logdiag.LogError(ctx, err)
				return b, stateDesc, root.ErrAlreadyPrinted
			}
		}

		// Open direct engine state once for all subsequent operations (ExportState, CalculatePlan, Apply, etc.)
		// A migrated-from-Terraform state is already open (seeded in memory above), so skip the disk open.
		needDirectState := stateDesc.Engine.IsDirect() && needsState
		var localPath string
		if needDirectState && !b.DeploymentBundle.StateDB.IsOpen() {
			_, localPath = b.StateFilenameDirect(ctx)
			if !stateDesc.IsDMS() {
				if err := b.DeploymentBundle.StateDB.Open(ctx, localPath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}); err != nil {
					logdiag.LogError(ctx, err)
					return b, stateDesc, root.ErrAlreadyPrinted
				}
			}
		}

		stateMode := dstate.WritingFile
		switch {
		case stateDesc.IsDMS():
			// DMS-only state must keep its service-backed source.
			stateMode = dstate.WritingDeploymentHistoryOnly
		case opts.Deploy || opts.PreDeployChecks:
			// Deploy and plan follow the current configuration.
			decision := <-recordsHistory
			if decision.Err != nil {
				log.Warnf(ctx, "Skipping deployment history: could not check whether this workspace is enrolled: %s", decision.Err)
				keepRecordedDeploymentID(ctx, b)
			}
			if decision.Records {
				stateMode = dstate.WritingDeploymentHistoryShadow
			}
			// A failed check is only ever an auto decision (an explicit setting never asks), so
			// the ids keepRecordedDeploymentID stamps follow the same rule as an enrolled deploy.
			b.DeploymentBundle.HistoryAutoEnrolled = decision.Auto && (decision.Records || decision.Err != nil)
			b.DeploymentBundle.StateDB.SetHistoryMarker(decision.Records)
		case b.DeploymentBundle.StateDB.RecordsHistory():
			// Other operations, including destroy, follow loaded state instead of configuration.
			stateMode = dstate.WritingDeploymentHistoryShadow
		}

		if needDirectState && stateMode == dstate.WritingDeploymentHistoryShadow {
			if !cmdctx.HasWorkspaceClient(ctx) {
				ctx = cmdctx.SetWorkspaceClient(ctx, b.WorkspaceClient(ctx))
			}
			var err error
			dmsDeployment, err = prepareDeploymentHistoryShadow(ctx, b)
			if err != nil {
				log.Warnf(ctx, "Could not read deployment history: %s", err)
				keepRecordedDeploymentID(ctx, b)
			}
		}

		if needDirectState && stateMode == dstate.WritingDeploymentHistoryOnly {
			var err error
			dmsDeploymentID, dmsDeployment, err = dms.FetchDeployment(ctx, b.WorkspaceClient(ctx), b.Config.Workspace.StatePath)
			if err != nil {
				logdiag.LogError(ctx, err)
				return b, stateDesc, root.ErrAlreadyPrinted
			}

			// Stamp the deployment and the version this run records onto every job and pipeline so
			// the plan carries them. version_id is always known (last recorded + 1); deployment_id
			// does not exist until a first deploy creates it, so it is left off here and the deploy
			// phase stamps the created id.
			lastVersionID, err := parseLastVersionID(dmsDeployment)
			if err != nil {
				logdiag.LogError(ctx, err)
				return b, stateDesc, root.ErrAlreadyPrinted
			}
			nextVersion := lastVersionID + 1
			muts := []bundle.Mutator{metadata.AnnotateDeploymentVersion(nextVersion)}
			if dmsDeploymentID != "" {
				bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
					b.Config.Bundle.Deployment.DeploymentID = dmsDeploymentID
					b.Config.Bundle.Deployment.LatestVersionID = lastVersionID
				})
				muts = append(muts, metadata.AnnotateDeployment(dmsDeploymentID))
			}
			bundle.ApplySeqContext(ctx, b, muts...)
			if logdiag.HasError(ctx) {
				return b, stateDesc, root.ErrAlreadyPrinted
			}
			// StateDB.Open builds the DMS client from the workspace client on the context.
			if !cmdctx.HasWorkspaceClient(ctx) {
				ctx = cmdctx.SetWorkspaceClient(ctx, b.WorkspaceClient(ctx))
			}
			if err := b.DeploymentBundle.StateDB.Open(ctx, localPath, dstate.WritingDeploymentHistoryOnly, dstate.WithRecovery(false), dstate.OpenDmsArgs{DeploymentID: dmsDeploymentID, LastVersionID: lastVersionID}); err != nil {
				logdiag.LogError(ctx, err)
				return b, stateDesc, root.ErrAlreadyPrinted
			}
		}

		if needDirectState {
			// Warn when the state was last written by a newer CLI than the one
			// running now. The state schema version is a hard gate (dstate.Open
			// rejects a too-new state_version), but a state can be written by a
			// newer CLI that shares this schema; that is allowed, and this only
			// hints that a downgrade may be unintended.
			currentVersion := build.GetInfo().Version
			if stateVersion := b.DeploymentBundle.StateDB.StateCLIVersion(); isNewerVersion(stateVersion, currentVersion) {
				log.Warnf(ctx, "State was last deployed with CLI version %s but current version is %s", stateVersion, currentVersion)
			}
		}

		// These are not safe in plan/deploy because they insert empty config settings for deleted resources.
		if opts.InitIDs || opts.ErrorOnEmptyState {
			state := b.DeploymentBundle.ExportState(ctx)
			var modes []statemgmt.LoadMode
			if opts.ErrorOnEmptyState {
				modes = append(modes, statemgmt.ErrorOnEmptyState)
				if len(state) == 0 && opts.EmptyStateFunc != nil {
					if err := opts.EmptyStateFunc(ctx, b); err != nil {
						logdiag.LogError(ctx, err)
						return b, stateDesc, root.ErrAlreadyPrinted
					}
				}
			}
			mutators := []bundle.Mutator{
				statemgmt.Load(state, modes...),
			}
			if opts.InitIDs {
				mutators = append(mutators, mutator.ResolveResourceReferencesForDisplay())
			}
			bundle.ApplySeqContext(ctx, b, mutators...)
			if logdiag.HasError(ctx) {
				return b, stateDesc, root.ErrAlreadyPrinted
			}
		}

		// --plan: the engine is now known and the state is open, so validate and load the
		// precomputed plan. Artifact uploads are handled inside Deploy by extracting remote
		// paths from the plan's new_state and finding the matching local files.
		if opts.ReadPlanPath != "" {
			var err error
			plan, err = deployplan.LoadPlanFromFile(opts.ReadPlanPath)
			if err != nil {
				logdiag.LogError(ctx, err)
				return b, stateDesc, root.ErrAlreadyPrinted
			}
			currentVersion := build.GetInfo().Version
			if plan.CLIVersion != currentVersion {
				log.Warnf(ctx, "Plan was created with CLI version %s but current version is %s", plan.CLIVersion, currentVersion)
			}

			if err := direct.ValidatePlanAgainstState(&b.DeploymentBundle.StateDB, plan); err != nil {
				logdiag.LogError(ctx, err)
				return b, stateDesc, root.ErrAlreadyPrinted
			}

			// --select narrows a saved plan the same way it narrows a fresh one.
			if len(b.Select) > 0 {
				// A selector that names nothing in the bundle gets the same error as without --plan.
				selected, err := resolveSelectedResources(ctx, b)
				if err != nil {
					logdiag.LogError(ctx, err)
					return b, stateDesc, root.ErrAlreadyPrinted
				}
				// Everything --select names, by name or by pattern, must be in the saved plan;
				// otherwise the deploy would silently skip part of the selection.
				var missing []string
				for _, key := range selected {
					if _, ok := plan.Plan[key]; !ok {
						missing = append(missing, strings.TrimPrefix(key, "resources."))
					}
				}
				if len(missing) > 0 {
					logdiag.LogError(ctx, fmt.Errorf("%s: the saved plan does not include %s, which --select names; make the plan with this --select", opts.ReadPlanPath, strings.Join(missing, ", ")))
					return b, stateDesc, root.ErrAlreadyPrinted
				}
				if err := plan.FilterToSelected(ctx, b.Select); err != nil {
					logdiag.LogError(ctx, fmt.Errorf("%s: %w", opts.ReadPlanPath, err))
					return b, stateDesc, root.ErrAlreadyPrinted
				}
			}

			// Also covers a plan saved with --select, deployed without it; older CLIs did not record
			// NotSelected, and a full plan holds every resource in the state, so it always passes.
			// With --select here, adding the resources to it is the fix; without, only a new plan.
			if err := b.DeploymentBundle.CheckRenamesMoveOnlySelected(b.WorkspaceClient(ctx), plan, len(b.Select) == 0); err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", opts.ReadPlanPath, err))
				return b, stateDesc, root.ErrAlreadyPrinted
			}

			// A plan saved by an older CLI was not checked when it was made.
			if err := plan.CheckReferencesToDeleted(); err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", opts.ReadPlanPath, err))
				return b, stateDesc, root.ErrAlreadyPrinted
			}

			// A saved plan skips PreDeployChecks, so reject one that overwrites a remote
			// edit here, before the predeploy script and the uploads. phases.Deploy
			// checks newly computed plans instead.
			bundle.ApplyContext(ctx, b, deploy.CheckPlanModifiedRemotely(plan))
			if logdiag.HasError(ctx) {
				return b, stateDesc, root.ErrAlreadyPrinted
			}

			// Check after --select narrows the plan: a value that can't be restored
			// for a resource the selection drops must not block the deploy.
			if errs := direct.CheckSensitivePlanValues(&b.Config, plan); len(errs) > 0 {
				for _, err := range errs {
					logdiag.LogError(ctx, err)
				}
				return b, stateDesc, root.ErrAlreadyPrinted
			}
		}

		// Reject an unknown --select before PreDeployChecks and the predeploy script
		// (and well before deploy uploads anything). Deletion targets live only in state,
		// so this is the earliest point a selector can be checked. Note: for a valid
		// deletion target whose live dependent makes it unsafe to delete, the predeploy
		// script still runs before validate.PlanReferencesAfterBuild (below) reports the
		// conflict; that case requires the offline plan to detect it. Skipped for a saved plan (plan != nil),
		// which FilterToSelected already filtered above; a fresh plan is filtered in RunPlan.
		if (opts.Deploy || opts.PreDeployChecks) && plan == nil && len(b.Select) > 0 {
			if err := validateSelectedResources(ctx, b); err != nil {
				logdiag.LogError(ctx, err)
				return b, stateDesc, root.ErrAlreadyPrinted
			}
		}
	}

	if opts.PreDeployChecks {
		downgradeWarningToError := !opts.Deploy
		phases.PreDeployChecks(ctx, b, downgradeWarningToError)

		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	} else if opts.ReadPlanPath != "" {
		// A saved plan is often applied from a fresh checkout (a separate CI job). The
		// deployment state's file list is what lets the file sync delete files removed
		// from the bundle, and its seq must keep increasing, so pull it here as well.
		bundle.ApplyContext(ctx, b, deploy.StatePullForSavedPlan())

		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	}

	// The predeploy script can generate or rewrite files that on_file_change
	// watches, so it has to run before those files are fingerprinted below. It
	// stays ahead of the deployment lock, as it was when phases.Deploy ran it.
	if opts.Deploy {
		bundle.ApplyContext(ctx, b, scripts.Execute(config.ScriptPreDeploy))
		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	}

	// Fingerprint on_file_change triggers once, after every step that can produce
	// a watched file: build and the predeploy script. Reads the sync root that
	// phases.Initialize resolves, so it is skipped along with it; `bundle deploy
	// --plan` recomputes fingerprints that the loaded plan then overrides with the
	// ones it recorded.
	if !opts.SkipInitialize && !opts.SkipFileTriggers {
		bundle.ApplyContext(ctx, b, mutator.ResolveJobRunFileTriggers())
		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	}

	// The source code digests of apps follow the same rules, but only deploy and plan
	// use them, and computing them reads every file under each started app's
	// source_code_path, so no other command pays for it. This also keeps them out of
	// the state `bundle deployment bind` records, which deploys nothing.
	if !opts.SkipInitialize && (opts.Deploy || opts.PreDeployChecks) {
		bundle.ApplyContext(ctx, b, mutator.ResolveAppSourceCodeDigests())
		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	}

	// Report a dependency cycle, a reference to a missing resource field, or a reference to a
	// resource that is not in the config or is planned for deletion, which the plan would reject,
	// before deploy uploads anything. It runs
	// after every step above that changes the config, so it checks what the plan sees (for
	// example, SecretScopeFixups adds a secret scope's ACL, which refers back to the scope); a
	// saved plan (--plan) is not planned again, so PreDeployChecks is off for it.
	if opts.Validate {
		validating = true
		bundle.ApplyContext(ctx, b, validate.PlanReferences())
		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
		validating = false
	}
	if opts.PreDeployChecks {
		bundle.ApplyContext(ctx, b, validate.PlanReferencesAfterBuild())
		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}
	}

	if opts.Deploy {
		var outputHandler sync.OutputHandler
		if opts.Verbose {
			outputHandler = func(ctx context.Context, c <-chan sync.Event) {
				sync.TextOutput(ctx, c, cmd.OutOrStdout())
			}
		}

		t3 := time.Now()
		phases.Deploy(ctx, b, outputHandler, libs, plan, dmsDeployment)
		b.Metrics.ExecutionTimes = append(b.Metrics.ExecutionTimes, protos.IntMapEntry{
			Key:   "phases.Deploy",
			Value: time.Since(t3).Milliseconds(),
		})

		if logdiag.HasError(ctx) {
			return b, stateDesc, root.ErrAlreadyPrinted
		}

		// A migrating deploy already backed up terraform.tfstate when it committed the
		// converted state above; this handles a plain direct deploy that still finds a
		// lingering remote terraform state.
		if b != nil && stateDesc != nil && !b.MigratingToDirect && stateDesc.HasRemoteTerraformState() {
			statemgmt.BackupRemoteTerraformState(ctx, b)

			if logdiag.HasError(ctx) {
				return b, stateDesc, root.ErrAlreadyPrinted
			}
		}
	}

	if opts.PostStateFunc != nil {
		if err := opts.PostStateFunc(ctx, b, stateDesc); err != nil {
			return b, stateDesc, err
		}
	}

	return b, stateDesc, nil
}

// migrateTerraformToDirect converts the bundle's Terraform state to the direct engine in memory.
// On success it advances stateDesc and metrics to the direct engine. Any failure (parse,
// conversion, plan check) is fatal and returns an error: the Terraform engine was removed, so there
// is no engine to fall back to. Nothing is committed here - deploy calls statemgmt.CommitMigration
// after approval, destroy commits as part of its teardown.
func migrateTerraformToDirect(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) error {
	if err := statemgmt.Migrate(ctx, b); err != nil {
		return fmt.Errorf("migrating Terraform state to the direct engine: %w", err)
	}
	stateDesc.Engine = engine.EngineDirect
	b.Metrics.StateEngine = engine.EngineDirect
	return nil
}

// ValidateEngineSetting rejects an invalid or removed engine setting. The direct
// engine is the only one, so a valid setting needs no further resolution.
// bundle.engine takes priority over DATABRICKS_BUNDLE_ENGINE: when it is set, the
// env var is not checked.
func ValidateEngineSetting(ctx context.Context, b *bundle.Bundle) error {
	configEngine := b.Config.Bundle.Engine

	if configEngine != engine.EngineNotSet {
		parsed, ok := engine.Parse(string(configEngine))
		if !ok {
			return fmt.Errorf("invalid value %q for bundle.engine (expected %q)", configEngine, engine.EngineDirect)
		}
		if parsed == engine.EngineTerraform && !b.AllowTerraformEngineConfig {
			return errors.New(engine.TerraformRemovedConfigMessage)
		}
		return nil
	}

	if b.AllowTerraformEngineConfig {
		return nil
	}

	envEngine, err := engine.FromEnv(ctx)
	if err != nil {
		return err
	}
	if envEngine == engine.EngineTerraform {
		return errors.New(engine.TerraformRemovedEnvMessage)
	}
	return nil
}

// parseLastVersionID parses the deployment's last recorded version, which the service reports
// as a string. It returns 0 when the deployment does not exist yet or has no recorded version.
func parseLastVersionID(dmsDeployment *bundledeployments.Deployment) (int, error) {
	if dmsDeployment == nil || dmsDeployment.LastVersionId == "" {
		return 0, nil
	}
	v, err := strconv.Atoi(dmsDeployment.LastVersionId)
	if err != nil {
		return 0, fmt.Errorf("failed to parse last_version_id %q: %w", dmsDeployment.LastVersionId, err)
	}
	return v, nil
}

// OpenDirectStateForRead opens the direct-engine state database read-only. When the bundle
// records deployment history the local state file is only a tombstone, so the resources are
// read from the deployment metadata service instead.
func OpenDirectStateForRead(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) error {
	_, localPath := b.StateFilenameDirect(ctx)
	if !stateDesc.IsDMS() {
		if err := b.DeploymentBundle.StateDB.Open(ctx, localPath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}); err != nil {
			return err
		}
		return nil
	}

	dmsDeploymentID, dmsDeployment, err := dms.FetchDeployment(ctx, b.WorkspaceClient(ctx), b.Config.Workspace.StatePath)
	if err != nil {
		return err
	}
	lastVersionID, err := parseLastVersionID(dmsDeployment)
	if err != nil {
		return err
	}
	// StateDB.Open builds the DMS client from the workspace client on the context, so ensure one is set.
	if !cmdctx.HasWorkspaceClient(ctx) {
		ctx = cmdctx.SetWorkspaceClient(ctx, b.WorkspaceClient(ctx))
	}
	if err := b.DeploymentBundle.StateDB.Open(ctx, localPath, dstate.WritingDeploymentHistoryOnly, dstate.WithRecovery(false), dstate.OpenDmsArgs{DeploymentID: dmsDeploymentID, LastVersionID: lastVersionID}); err != nil {
		return err
	}
	return nil
}

// prepareDeploymentHistoryShadow reads version metadata, never resource state, from DMS.
func prepareDeploymentHistoryShadow(ctx context.Context, b *bundle.Bundle) (*bundledeployments.Deployment, error) {
	id, deployment, err := dms.FetchDeployment(ctx, b.WorkspaceClient(ctx), b.Config.Workspace.StatePath)
	if err != nil {
		return nil, err
	}
	lastVersion, err := parseLastVersionID(deployment)
	if err != nil {
		return nil, err
	}
	db := &b.DeploymentBundle.StateDB
	db.DeploymentID, db.VersionID = id, lastVersion
	bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
		b.Config.Bundle.Deployment.DeploymentID = id
		b.Config.Bundle.Deployment.LatestVersionID = lastVersion
	})
	bundle.ApplyContext(ctx, b, metadata.AnnotateDeploymentVersion(max(db.Data.Serial, lastVersion)+1))
	if id != "" {
		bundle.ApplyContext(ctx, b, metadata.AnnotateDeployment(id))
	}
	return deployment, nil
}

// keepRecordedDeploymentID stamps each job and pipeline with the deployment_id the saved state
// recorded, for a deploy that could not read deployment history or check enrollment. Without it the
// deploy would clear the id, and an auto-enrolled deployment would not put it back until the
// resource changes for another reason. A resource uses its own saved id; one the state has not
// recorded yet (just bound or added) uses the id the others share, if they agree on one.
func keepRecordedDeploymentID(ctx context.Context, b *bundle.Bundle) {
	saved := map[string]string{}
	shared := map[string]struct{}{}
	for key, entry := range b.DeploymentBundle.StateDB.Data.State {
		if !strings.HasPrefix(key, "resources.jobs.") && !strings.HasPrefix(key, "resources.pipelines.") {
			continue
		}
		var state struct {
			Deployment struct {
				DeploymentID string `json:"deployment_id"`
			} `json:"deployment"`
		}
		if json.Unmarshal(entry.State, &state) == nil && state.Deployment.DeploymentID != "" {
			saved[key] = state.Deployment.DeploymentID
			shared[state.Deployment.DeploymentID] = struct{}{}
		}
	}
	if len(saved) == 0 {
		return
	}
	idFor := func(key string) string {
		if id := saved[key]; id != "" {
			return id
		}
		if len(shared) == 1 {
			for id := range shared {
				return id
			}
		}
		return ""
	}
	bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
		for name, job := range b.Config.Resources.Jobs {
			if id := idFor("resources.jobs." + name); id != "" && job.Deployment != nil {
				job.Deployment.DeploymentId = id
			}
		}
		for name, pipeline := range b.Config.Resources.Pipelines {
			if id := idFor("resources.pipelines." + name); id != "" && pipeline.Deployment != nil {
				pipeline.Deployment.DeploymentId = id
			}
		}
	})
}

// isNewerVersion reports whether the state's recorded CLI version is strictly
// newer than the running build. Both are bare versions without a leading "v".
// An empty stateVersion (state not written by any CLI yet) or an unparseable
// version returns false, so we never warn on missing or malformed data.
func isNewerVersion(stateVersion, currentVersion string) bool {
	sv := "v" + stateVersion
	cv := "v" + currentVersion
	if !semver.IsValid(sv) || !semver.IsValid(cv) {
		return false
	}
	return semver.Compare(sv, cv) > 0
}

func rejectDefinitions(ctx context.Context, b *bundle.Bundle) {
	if b.Config.Definitions != nil {
		v := dyn.GetValue(b.Config.Value(), "definitions")
		loc := v.Locations()
		filename := "input yaml"
		if len(loc) > 0 {
			filename = filepath.ToSlash(loc[0].File)
		}
		logdiag.LogError(ctx, errors.New(filename+` seems to be formatted for open-source Spark Declarative Pipelines.
Pipelines CLI currently only supports Lakeflow Spark Declarative Pipelines development.
To see an example of a supported pipelines template, create a new Pipelines CLI project with "pipelines init".`))
	}
}

// WithLineage tags the user agent and the command's telemetry with the hashed state
// lineage, so requests and events from different CLI invocations against the same
// deployment can be correlated. Before the first deploy there is no lineage and nothing
// is added; the deploy that saves the first state tags its telemetry with
// statemgmt.ReportSavedLineage.
func WithLineage(ctx context.Context, stateDesc *statemgmt.StateDesc) context.Context {
	lineage := stateDesc.LineageHash()
	if lineage == "" {
		return ctx
	}
	telemetry.SetStateLineageHash(ctx, lineage)
	return useragent.InContext(ctx, "lineage", lineage)
}
