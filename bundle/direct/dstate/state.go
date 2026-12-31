package dstate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"uuid"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/statemgmt/resourcestate"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

const (
	// currentStateVersion is the schema version written by this CLI and the version
	// legacy states are migrated up to on load.
	currentStateVersion = 3
	initialBufferSize   = 64 * 1024
	maxWalEntrySize     = 10 * 1024 * 1024
	walSuffix           = ".wal"
)

// FeatureDeploymentHistory marks a state whose resources are also recorded with the
// deployment metadata service. Both stores are kept in step, so the marker is what tells a
// reader the two already agree. A CLI that does not know the name refuses the state rather
// than deploying over a deployment it would leave the service out of step with.
//
// The marker is sticky: once a deployment is recorded, the service holds resources that a
// CLI which is not recording must not touch. So turning recording off does not clear it, and
// deploying such a state without recording is refused.
const FeatureDeploymentHistory = "deployment_history"

// FeatureDeploymentHistoryShadow requires writers to attempt DMS history recording.
// Resource state stays in resources.json; recording errors only warn.
const FeatureDeploymentHistoryShadow = "deployment_history_shadow"

// FeatureAdoptionProvenance distinguishes observed recovery state from successfully adopted state.
const FeatureAdoptionProvenance = "adoption_provenance"

// featuresDocURL explains the state-features mechanism in the error shown when this CLI refuses a
// state that depends on a feature it does not recognize.
const featuresDocURL = "https://docs.databricks.com/aws/en/dev-tools/bundles/state-features#state-features"

// recognizedFeatures is the set of state feature flags this CLI understands. A state depending on
// any feature not listed here is refused (see checkStateFeatures), so a newer CLI's feature is not
// silently clobbered by this one.
var recognizedFeatures = map[string]struct{}{
	FeatureDeploymentHistory:       {},
	FeatureDeploymentHistoryShadow: {},
	FeatureAdoptionProvenance:      {},
}

// assertNoUnsupportedFeatures refuses a state that depends on a feature this CLI does not recognize.
func assertNoUnsupportedFeatures(features map[string]struct{}) error {
	var unsupported []string
	for feature := range features {
		if _, ok := recognizedFeatures[feature]; !ok {
			unsupported = append(unsupported, feature)
		}
	}
	if len(unsupported) == 0 {
		return nil
	}
	slices.Sort(unsupported)
	return fmt.Errorf("the deployment state requires features this CLI does not support: %s; upgrade to the latest CLI version and see %s for more information", strings.Join(unsupported, ", "), featuresDocURL)
}

// errStaleWAL is returned when the WAL serial is behind the expected serial.
// The caller should delete the stale WAL and proceed normally.
var errStaleWAL = errors.New("stale WAL")

// ErrUnsettingRecording is returned by Open when an operation that does not support deployment
// history (such as unbind) reaches a recorded state. Callers present an operation-appropriate
// message via errors.Is.
var ErrUnsettingRecording = errors.New("this operation is not supported for a deployment that records deployment history")

type DeploymentState struct {
	Path    string
	Data    Database
	mu      sync.Mutex
	walFile io.WriteCloser

	// walStore holds the WAL. It is taken from the context of Open or UpgradeToWrite.
	walStore WALStore

	// persistedFeatures tracks disk markers separately from configuration changes in Data.
	persistedFeatures map[string]struct{}

	// mode controls where resource state is read and written, whether DMS
	// history is recorded, and whether DMS errors fail the deployment.
	mode Mode

	// Maps resource key to ID. Unlike Data.State, this is up to date during writes (deploys).
	stateIDs map[string]string

	// operationBuffer records each state write with DMS. Nil unless the bundle records deployment
	// history, in which case InitializeOperationBuffer installs it once the version exists.
	operationBuffer      *dms.OperationBuffer
	operationBufferStats *dms.OperationBufferStats

	// versionCompleted makes CompleteVersion a no-op after the first call, so a deferred safety-net
	// completion after an explicit one does nothing.
	versionCompleted bool

	// adoptionPendingRecorded is set when this run sent a pending adoption observation to the
	// service, which Data.State does not show, so Finalize keeps the adoption_provenance fence.
	adoptionPendingRecorded bool

	// DeploymentID is the recorded deployment's id. Set at Open, or by the first deploy that creates
	// the deployment, which Open cannot know about.
	DeploymentID string

	// VersionID is the service-owned counter for recorded deployments. A copy is stored in
	// resources.json as Serial to ensure outdated resource state is not read.
	// Open always takes the authoritative value from the service.
	VersionID int
}

// OpenDmsArgs identifies the recorded deployment Open reads from. The zero value means the
// bundle does not record deployment history, or no deployment exists for it yet.
type OpenDmsArgs struct {
	// DeploymentID is the deployment's server-minted id.
	DeploymentID string

	// LastVersionID is the most recent version the service has recorded, zero when it has none.
	// Open takes the state's version from it: the service owns the number.
	//
	// Equivalent to serial for a file based deployment that uses resources.json to track state,
	LastVersionID int
}

type Header struct {
	StateVersion int `json:"state_version"`

	// CLIVersion is the version of the CLI that last wrote this state. It is
	// refreshed from the WAL header on every deploy that commits changes, so it
	// tracks the most recent writer rather than the CLI that created the state.
	CLIVersion string `json:"cli_version"`

	Lineage string `json:"lineage"`

	// Serial counts state writes. For recorded deployments it is a copy of the current DMS version
	// to ensure outdated resource state is not read; the service remains the source of truth.
	Serial int `json:"serial,omitempty"`

	// Features maps each feature flag this state depends on to a (currently empty)
	// value. It is read to detect a state that depends on features this CLI lacks and
	// refuse it (see migrateState). It is a map so a future CLI can attach per-feature
	// data without reshaping the state. Empty/omitted for states that use no features.
	Features map[string]struct{} `json:"features,omitempty"`
}

type Database struct {
	Header

	// Maps resource key to ResourceEntry which includes ID + full serialized state.
	// This is not updated during write/deploy, those writes go to WAL instead.
	// The State is then reconstructed from WAL.
	State map[string]ResourceEntry `json:"state"`
}

type ResourceEntry struct {
	ID              string                      `json:"__id__"`
	State           json.RawMessage             `json:"state"`
	DependsOn       []deployplan.DependsOnEntry `json:"depends_on,omitempty"`
	AdoptionPending bool                        `json:"adoption_pending,omitempty"`
	// DeletionPending marks a resource whose delete went through while the deploy waits for it to
	// be gone (see MarkDeletionPending). The next plan resumes that wait instead of deleting again.
	DeletionPending bool `json:"deletion_pending,omitempty"`
}

type WALEntry struct {
	Key   string         `json:"k"`
	Value *ResourceEntry `json:"v,omitempty"` // nil means delete
}

// InitializeOperationBuffer opens the operation buffer that records each subsequent state write with
// DMS under deploymentID and versionID, so what the service holds mirrors the WAL. It uses the client
// Open built, so it is called only when the deployment records history, and once the version exists
// (after approval) - which is why it is not an Open option. It also records the id a first deploy
// just created, which Open could not know, so CompleteVersion later has it.
func (db *DeploymentState) InitializeOperationBuffer(ctx context.Context, deploymentID string, versionID, operationCount int) {
	db.mu.Lock()
	defer db.mu.Unlock()
	options := dms.BufferOptions{
		BestEffort:           db.mode == WritingDeploymentHistoryShadow,
		StagedOperationCount: operationCount,
	}
	db.operationBuffer = dms.StartOperationBuffer(ctx, deploymentID, versionID, options)
	db.DeploymentID = deploymentID
	db.VersionID = versionID
}

// getOperationBuffer returns the buffer for the open version, nil when no version is open.
func (db *DeploymentState) getOperationBuffer() *dms.OperationBuffer {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.operationBuffer
}

// OperationBufferStats returns history measurements, including after version completion.
func (db *DeploymentState) OperationBufferStats() *dms.OperationBufferStats {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.operationBuffer != nil {
		stats := db.operationBuffer.Stats()
		return &stats
	}
	return db.operationBufferStats
}

// RecordingError reports whether recording state writes to the service has failed, so the apply
// stops touching resources once the service is no longer keeping up. While a failed write is
// being retried it waits for the outcome, so no resource changes while its record may be lost. File-backed history modes
// always return nil so history recording errors do not block the deployment; resource state
// remains recoverable from the WAL.
func (db *DeploymentState) RecordingError() error {
	if !db.IsDeploymentMetadataService() {
		// TODO: Warn users when history recording fails in deployment history shadow modes.
		return nil
	}
	buf := db.getOperationBuffer()
	if buf == nil {
		return nil
	}
	return buf.WaitErr()
}

// CompleteVersion marks the recorded version done, reporting whether it completed here. A no-op
// returning false when no version was created (the bundle does not record history, or a deploy was
// declined) or the version was already completed, so a deferred safety-net call after an explicit
// one does nothing. Finalize has already drained the buffered operations. It reads only fields that
// survive Finalize's reset and asserts nothing, so it is safe to call after the state is closed.
func (db *DeploymentState) CompleteVersion(ctx context.Context, success bool) (bool, error) {
	if !db.RecordsHistory() {
		return false, nil
	}

	db.mu.Lock()
	buf := db.operationBuffer
	if buf == nil || db.versionCompleted {
		db.mu.Unlock()
		return false, nil
	}
	db.versionCompleted = true
	deploymentID, versionID := db.DeploymentID, db.VersionID
	db.reset()
	db.mu.Unlock()

	// Stopped first: a heartbeat racing the completion would be rejected for nothing.
	buf.Stop()

	// A recording failure fails the version even when the caller counted the deploy a success: the
	// service does not then hold everything the WAL does. Finalize already drained and surfaced it;
	// this reads the drained buffer's error so a destroy whose uploads failed keeps its record.
	if buf.Err() != nil {
		success = false
	}

	reason := bundledeployments.VersionCompleteVersionCompleteSuccess
	if !success {
		reason = bundledeployments.VersionCompleteVersionCompleteFailure
	}
	w := cmdctx.WorkspaceClient(ctx)
	// The service accepts completing a version again with the same reason, so a completion whose
	// response was lost can be retried.
	_, err := retry.With(ctx, retry.IsTransient, func(context.Context) (*bundledeployments.Version, error) {
		return w.BundleDeployments.CompleteVersion(ctx, bundledeployments.CompleteVersionRequest{
			Name:             dms.VersionName(deploymentID, versionID),
			CompletionReason: reason,
		})
	})
	if err != nil {
		return false, err
	}
	log.Infof(ctx, "Completed deployment version: deployment=%s version=%d reason=%s", deploymentID, versionID, reason)
	// Report the success value the version completed with, not merely that it completed: a destroy
	// deletes the deployment record only for a version that completed successfully.
	return success, nil
}

// RecordFailure records that a resource did not apply, so the history says why rather than
// leaving the resource out. resourceID is the id it had before the failure. adoptedState
// supplies the remote state read by the plan when adoption has not written state yet.
func (db *DeploymentState) RecordFailure(resourceKey, resourceID string, adoptedState *ResourceEntry, cause error) {
	if !db.RecordsHistory() {
		return
	}

	// Re-state the last observed resource when available. An empty resourceID means there is
	// nothing left: a create that never landed, or a recreate whose delete already went through.
	entry, hasEntry := db.GetResourceEntry(resourceKey)
	if adoptedState != nil && (resourceID == "" || entry.AdoptionPending) {
		entry = *adoptedState
		resourceID = entry.ID
		hasEntry = true
	}
	var recorded json.RawMessage
	if resourceID != "" && hasEntry && len(entry.State) > 0 {
		var err error
		recorded, err = json.Marshal(RecordedState{State: entry.State, DependsOn: entry.DependsOn, AdoptionPending: entry.AdoptionPending, DeletionPending: entry.DeletionPending})
		if err != nil {
			// Nothing the caller can act on, so record the failure without the state.
			recorded = nil
		}
	}

	// A failure is normally recorded only while a version is open, so the buffer is set; nil means
	// no version was created, and there is nothing to record against.
	if buf := db.getOperationBuffer(); buf != nil {
		if buf.RecordFailure(resourceKey, resourceID, recorded, cause) && recorded != nil && entry.AdoptionPending {
			db.mu.Lock()
			db.adoptionPendingRecorded = true
			db.mu.Unlock()
		}
	}
}

func NewDatabase(lineage string, serial int) Database {
	return Database{
		StateVersion: currentStateVersion,
		CLIVersion:   build.GetInfo().Version,
		Lineage:      lineage,
		Serial:       serial,
		State:        make(map[string]ResourceEntry),
	}
}

// SaveState records the resource's state after an operation was applied to it.
func (db *DeploymentState) SaveState(ctx context.Context, key, newID string, state any, dependsOn []deployplan.DependsOnEntry) error {
	jsonMessage, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return db.saveEntry(ctx, key, ResourceEntry{
		ID:        newID,
		State:     json.RawMessage(jsonMessage),
		DependsOn: dependsOn,
	}, false)
}

// MarkDeletionPending records that the resource at id was deleted and is still being torn down,
// keeping the state and edges its entry had when the deploy started. The entry stays until
// DeleteState, so a wait that fails or is interrupted is resumed by the next deploy or destroy.
// History records it as in progress: the delete is not done until the wait ends.
func (db *DeploymentState) MarkDeletionPending(ctx context.Context, key, id string) error {
	entry, _ := db.GetResourceEntry(key)
	entry.ID = id
	entry.AdoptionPending = false
	entry.DeletionPending = true
	return db.saveEntry(ctx, key, entry, true)
}

// saveEntry writes entry for key. inProgress records the operation as unfinished in history.
func (db *DeploymentState) saveEntry(ctx context.Context, key string, entry ResourceEntry, inProgress bool) error {
	db.AssertOpenedForWrite()
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.Data.State == nil {
		db.Data.State = make(map[string]ResourceEntry)
	}
	newID := entry.ID
	dependsOn := entry.DependsOn

	var err error
	switch db.mode {
	case WritingFile:
		err = appendJSONLine(db.walFile, WALEntry{Key: key, Value: &entry})
		if err == nil {
			db.stateIDs[key] = newID
		}
		return err
	case WritingDeploymentHistoryOnly:
		db.Data.State[key] = entry
		db.stateIDs[key] = newID
		if buf := db.operationBuffer; buf != nil {
			recorded, err := json.Marshal(RecordedState{State: entry.State, DependsOn: dependsOn, DeletionPending: entry.DeletionPending})
			if err != nil {
				return err
			}
			buf.RecordOperation(ctx, key, inProgress, newID, recorded)
		}
		return nil

	case WritingDeploymentHistoryShadow:
		// File-backed modes record history only after the WAL append succeeds.
		if err := appendJSONLine(db.walFile, WALEntry{Key: key, Value: &entry}); err != nil {
			return err
		}
		db.stateIDs[key] = newID
		if buf := db.operationBuffer; buf != nil {
			recorded, err := json.Marshal(RecordedState{State: entry.State, DependsOn: dependsOn, DeletionPending: entry.DeletionPending})
			if err != nil {
				return err
			}
			buf.RecordOperation(ctx, key, inProgress, newID, recorded)
		}
		return nil

	default:
		return fmt.Errorf("cannot save state in mode %d", db.mode)
	}
}

// DeleteState drops the resource's state entry: the resource is gone. inProgress records the
// operation as unfinished, which is what the first half of a recreate wants - an interrupted
// deploy must not leave the resource described as finished.
func (db *DeploymentState) DeleteState(ctx context.Context, key string, inProgress bool) error {
	db.AssertOpenedForWrite()
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.Data.State == nil {
		return nil
	}
	// Read before the delete below: DMS needs the id to say which resource went away.
	deletedID := db.stateIDs[key]

	switch db.mode {
	case WritingFile:
		if err := appendJSONLine(db.walFile, WALEntry{Key: key}); err != nil {
			return err
		}
		delete(db.stateIDs, key)
		return nil
	case WritingDeploymentHistoryOnly:
		delete(db.Data.State, key)
		if buf := db.operationBuffer; buf != nil {
			buf.RecordOperation(ctx, key, inProgress, deletedID, nil)
		}
		delete(db.stateIDs, key)
		return nil

	case WritingDeploymentHistoryShadow:
		if err := appendJSONLine(db.walFile, WALEntry{Key: key}); err != nil {
			return err
		}
		if buf := db.operationBuffer; buf != nil {
			buf.RecordOperation(ctx, key, inProgress, deletedID, nil)
		}
		delete(db.stateIDs, key)
		return nil

	default:
		return fmt.Errorf("cannot delete state in mode %d", db.mode)
	}
}

func (db *DeploymentState) GetResourceEntry(key string) (ResourceEntry, bool) {
	// Note, if opened for write, you get the state that you had at the beginning of deploy, not most recent one
	db.AssertOpenedForReadOrWrite()
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.Data.State == nil {
		return ResourceEntry{}, false
	}

	result, ok := db.Data.State[key]
	return result, ok
}

// GetResourceID returns the ID of the resource for the given key, or an empty string if not found.
func (db *DeploymentState) GetResourceID(key string) string {
	db.AssertOpenedForReadOrWrite()
	db.mu.Lock()
	defer db.mu.Unlock()

	return db.stateIDs[key]
}

// StateCLIVersion returns the CLI version that last wrote the state, or an empty
// string if the state does not record one (a fresh state that this CLI has not
// written yet). It is the version stored in the on-disk header, not the running
// build's version.
func (db *DeploymentState) StateCLIVersion() string {
	db.AssertOpenedForReadOrWrite()
	db.mu.Lock()
	defer db.mu.Unlock()

	return db.Data.CLIVersion
}

// StateFeatures returns the feature flags this state depends on, the signal a plan
// carries so deploy --plan can reject a plan built for a different feature set.
func (db *DeploymentState) StateFeatures() map[string]struct{} {
	db.mu.Lock()
	defer db.mu.Unlock()
	// Copied so callers cannot modify the state's set of features.
	return maps.Clone(db.Data.Features)
}

// EnableAdoptionProvenance fences older history writers before an approved adoption is staged.
func (db *DeploymentState) EnableAdoptionProvenance() {
	if !db.RecordsHistory() {
		return
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.Data.Features == nil {
		db.Data.Features = make(map[string]struct{})
	}
	db.Data.Features[FeatureAdoptionProvenance] = struct{}{}
}

// settleAdoptionProvenance sets the adoption_provenance fence while a pending adoption observation
// remains, and drops it otherwise when canDrop is set, so adoptions that matched or succeeded do not
// keep older CLIs out of the target. It reports whether it changed the features. Callers must hold
// db.mu.
//
// Service-backed state lists every pending observation. A shadow file never holds one, and its
// readers take state from the file, so observations left in the service by earlier runs do not
// keep the fence there.
func (db *DeploymentState) settleAdoptionProvenance(canDrop bool) bool {
	pending := db.adoptionPendingRecorded
	for _, entry := range db.Data.State {
		pending = pending || entry.AdoptionPending
	}
	_, fenced := db.Data.Features[FeatureAdoptionProvenance]
	switch {
	case pending && !fenced:
		// The fence is pushed before apply only for adoptions that write; a matching adoption
		// whose state write failed reaches here without one.
		if db.Data.Features == nil {
			db.Data.Features = make(map[string]struct{})
		}
		db.Data.Features[FeatureAdoptionProvenance] = struct{}{}
		return true
	case !pending && fenced && canDrop:
		delete(db.Data.Features, FeatureAdoptionProvenance)
		return true
	default:
		return false
	}
}

// GetSerial reports the counter used to validate saved plans.
// WritingDeploymentHistoryOnly uses the service version; plain file modes use the file serial.
// File modes with history use the larger counter because either can advance independently.
func (db *DeploymentState) GetSerial() int {
	db.mu.Lock()
	defer db.mu.Unlock()
	switch db.mode {
	case WritingDeploymentHistoryOnly:
		return db.VersionID
	case ReadingFile, WritingDeploymentHistoryShadow:
		return max(db.VersionID, db.Data.Serial)
	default:
		return db.Data.Serial
	}
}

// isDeploymentMetadataService is IsDeploymentMetadataService for callers already holding db.mu.
func (db *DeploymentState) isDeploymentMetadataService() bool {
	return db.mode == WritingDeploymentHistoryOnly
}

// IsDeploymentMetadataService reports whether this deployment's resource state lives in the
// deployment metadata service rather than the state file. The state's features are the source of
// truth; valid only after Open.
func (db *DeploymentState) IsDeploymentMetadataService() bool {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.isDeploymentMetadataService()
}

// RecordsHistory reports whether the loaded file state or selected write mode records DMS history.
func (db *DeploymentState) RecordsHistory() bool {
	db.mu.Lock()
	defer db.mu.Unlock()
	switch db.mode {
	case ReadingFile:
		_, history := db.Data.Features[FeatureDeploymentHistoryShadow]
		return history
	case WritingDeploymentHistoryOnly, WritingDeploymentHistoryShadow:
		return true
	default:
		return false
	}
}

// SetHistoryMarker makes the state carry the shadow history marker, or not, so UpgradeToWrite
// picks the matching mode.
func (db *DeploymentState) SetHistoryMarker(on bool) {
	db.mu.Lock()
	defer db.mu.Unlock()
	if !on {
		delete(db.Data.Features, FeatureDeploymentHistoryShadow)
		return
	}
	if db.Data.Features == nil {
		db.Data.Features = make(map[string]struct{})
	}
	db.Data.Features[FeatureDeploymentHistoryShadow] = struct{}{}
}

// GetOrInitLineage returns the deployment lineage, generating and storing a new
// one if the state does not have one yet. It is the single place the lineage is
// initialized, shared so the direct deployment engine (when it writes state, via
// Open/UpgradeToWrite) and DMS (when it records a deployment) always agree on the
// value.
//
// DMS needs this before the engine writes state: it records the version at lock
// time, which is before the engine assigns the lineage at plan-apply time.
// Seeding db.Data.Lineage here means the subsequent write reuses the same value
// instead of minting a different one.
//
// It does not take db.mu: Open and UpgradeToWrite already hold it, and the DMS
// recorder calls it during deploy setup, before any concurrent state writes.
func (db *DeploymentState) GetOrInitLineage() string {
	if db.Data.Lineage == "" {
		db.Data.Lineage = uuid.New().String()
	}
	return db.Data.Lineage
}

// If true, then Open reads the WAL and merges it in the state. If false, and WAL is present, Open returns an error.
type WithRecovery bool

// Open loads deployment state and enables reads or writes according to mode:
//   - ReadingFile: reads resources.json; state writes are disabled.
//   - WritingFile: reads resources.json and opens a WAL for state writes.
//   - WritingDeploymentHistoryOnly: reads and writes resources through DMS; no WAL is opened.
//   - WritingDeploymentHistoryShadow: behaves like WritingFile and also records DMS history.
//     History errors do not fail the deployment.
//   - WritingDeploymentHistoryShadow: also persists a feature marker that rejects
//     older clients that do not support history recording.
//
// All modes read deployment metadata and feature markers from resources.json.
// Open rejects modes that conflict with those markers.
//
// File modes recover a leftover WAL only when withRecovery is set.
// DMS modes reject any leftover WAL.
//
// DMS reads require a workspace client on ctx. DMS writes and history recording
// start after a version exists and InitializeOperationBuffer is called.
func (db *DeploymentState) Open(ctx context.Context, path string, mode Mode, withRecovery WithRecovery, dmsDeployment OpenDmsArgs) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.Path != "" {
		panic(fmt.Sprintf("state already opened: %v, cannot open %v", db.Path, path))
	}

	err := db.unlockedOpen(ctx, path, mode, withRecovery, dmsDeployment)
	if err != nil {
		// A failed open must leave the receiver closed. unlockedOpen assigns
		// db.Path before every fallible step, so without this the receiver stays
		// half-initialized and the next Open on it hits the panic above instead
		// of reporting the real error.
		db.reset()
	}
	return err
}

// reset returns the receiver to the not-opened state. Callers must hold db.mu.
func (db *DeploymentState) reset() {
	if db.walFile != nil {
		db.walFile.Close()
		db.walFile = nil
	}
	db.Path = ""
	db.Data = Database{}
	db.stateIDs = nil
	db.persistedFeatures = nil
	db.adoptionPendingRecorded = false
	// Telemetry and destroy still need the mode and IDs after version completion.
	// Clear the recording buffer once CompleteVersion has copied it.
	if db.versionCompleted {
		stats := db.operationBuffer.Stats()
		db.operationBufferStats = &stats
		db.operationBuffer = nil
		db.versionCompleted = false
	}
}

func (db *DeploymentState) unlockedOpen(ctx context.Context, path string, mode Mode, withRecovery WithRecovery, dmsDeployment OpenDmsArgs) error {
	db.Path = path
	db.walStore = WALStoreFromContext(ctx)
	db.operationBufferStats = nil
	db.mode = mode
	db.DeploymentID = dmsDeployment.DeploymentID
	db.VersionID = dmsDeployment.LastVersionID

	// The state file is the source of truth for whether this deployment records history: read it
	// first.
	data, err := os.ReadFile(db.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			db.Data = NewDatabase("", 0)
		} else {
			return err
		}
	} else {
		if err := json.Unmarshal(data, &db.Data); err != nil {
			return err
		}
	}

	if err := migrateState(&db.Data); err != nil {
		return fmt.Errorf("migrating state %s: %w", path, err)
	}

	db.persistedFeatures = maps.Clone(db.Data.Features)
	db.stateIDs = make(map[string]string)
	for key, entry := range db.Data.State {
		db.stateIDs[key] = entry.ID
	}

	walPath := db.Path + walSuffix
	walExists, err := db.walStore.Exists(walPath)
	switch {
	case err != nil:
		return fmt.Errorf("failed to stat WAL file %s: %w", walPath, err)
	case !walExists:
		// no WAL, nothing to do
	default: // WAL exists
		switch {
		case mode == WritingDeploymentHistoryOnly:
			// A recorded deployment writes no WAL, so finding one means this state was written by a
			// deployment that did not record history. Refuse rather than discard it: the file is the
			// only record of that deploy's writes, and recording is refused below anyway.
			return fmt.Errorf("unexpected WAL file found at %s: this deployment records deployment history, which does not write one", walPath)
		case bool(withRecovery):
			if err := db.replayWAL(ctx); err != nil {
				return fmt.Errorf("reading state from %s: %w", path, err)
			}
		default:
			return fmt.Errorf("unexpected WAL file found at %s", walPath)
		}
	}

	// Reconcile the config against the state. A brand-new deployment is where recording begins, so
	// the config bootstraps the marker there. On an existing deployment the state is authoritative:
	// the config can neither start recording one that was not (its resources would be created a
	// second time) nor stop recording one that is (the service still holds it).
	_, recorded := db.Data.Features[FeatureDeploymentHistory]
	if mode == WritingDeploymentHistoryOnly && recorded && db.Data.Serial > dmsDeployment.LastVersionID {
		return fmt.Errorf("inconsistent deployment state: resource state serial (%d) is ahead of deployment history version (%d)", db.Data.Serial, dmsDeployment.LastVersionID)
	}
	switch {
	case mode == WritingDeploymentHistoryOnly && !recorded && len(db.Data.State) == 0:
		if db.Data.Features == nil {
			db.Data.Features = make(map[string]struct{}, 1)
		}
		db.Data.Features[FeatureDeploymentHistory] = struct{}{}
		recorded = true
	case mode == WritingDeploymentHistoryOnly && !recorded:
		return errors.New(`enabling experimental.deployment_history for an existing deployment is not supported

Run "databricks bundle destroy" first, then deploy again with deployment history enabled`)
	case mode != WritingDeploymentHistoryOnly && recorded:
		return ErrUnsettingRecording
	}

	if recorded {
		// The service is the source of truth for a recorded deployment; the file is a tombstone
		// carrying only the marker, and applyDMSState loads the resources the service holds.
		db.DeploymentID = dmsDeployment.DeploymentID

		if dmsDeployment.DeploymentID != "" {
			w := cmdctx.WorkspaceClient(ctx)
			recorded, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) ([]bundledeployments.Resource, error) {
				return w.BundleDeployments.ListResourcesAll(ctx, bundledeployments.ListResourcesRequest{
					Parent: dms.DeploymentName(dmsDeployment.DeploymentID),
				})
			})
			if err != nil {
				return fmt.Errorf("listing resources from the deployment history service: %w", err)
			}
			resources := make([]dms.Resource, len(recorded))
			for i, res := range recorded {
				// DMS keys drop the "resources." prefix; add it back for local state.
				resources[i] = dms.Resource{
					Key:   dms.StatePrefix + res.ResourceKey,
					ID:    res.ResourceId,
					State: res.State,
				}
			}
			if err := db.applyDMSState(resources); err != nil {
				return err
			}
		}

		// The service owns the version number; the state file stores a copy.
		// No deployment yet means no versions, hence zero.
		db.VersionID = dmsDeployment.LastVersionID
	}

	switch mode {
	case ReadingFile:
		return nil
	case WritingDeploymentHistoryOnly:
		return nil
	case WritingFile, WritingDeploymentHistoryShadow:
		return db.setupWal()
	}
	return nil
}

// OpenWithData initializes the state from an in-memory database without reading from disk.
// The state is opened in read mode; call UpgradeToWrite to transition to write mode.
func (db *DeploymentState) OpenWithData(path string, data Database) {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.Path != "" {
		panic(fmt.Sprintf("state already opened: %v, cannot open %v", db.Path, path))
	}

	db.Path = path
	db.mode = ReadingFile
	db.Data = data
	db.stateIDs = make(map[string]string)
	for key, entry := range data.State {
		db.stateIDs[key] = entry.ID
	}
}

func (db *DeploymentState) replayWAL(ctx context.Context) error {
	walPath := db.Path + walSuffix
	hasEntries, err := db.mergeWalIntoState(ctx)
	if err != nil {
		if errors.Is(err, errStaleWAL) {
			log.Debugf(ctx, "Deleting stale WAL file %s", walPath)
			_ = db.walStore.Remove(walPath)
			return nil
		}
		return fmt.Errorf("WAL recovery failed: %w", err)
	}
	if hasEntries {
		if err := db.unlockedSave(); err != nil {
			return err
		}
	}
	if err := db.walStore.Remove(walPath); err != nil {
		return fmt.Errorf("failed to remove WAL file %s: %w", walPath, err)
	}
	return nil
}

func (db *DeploymentState) mergeWalIntoState(ctx context.Context) (bool, error) {
	if db.walFile != nil {
		panic("internal error: walFile must be closed")
	}

	walPath := db.Path + walSuffix
	walFile, err := db.walStore.Open(walPath)
	if err != nil {
		return false, fmt.Errorf("failed to open WAL file %s: %w", walPath, err)
	}
	defer walFile.Close()

	scanner := bufio.NewScanner(walFile)
	scanner.Buffer(make([]byte, 0, initialBufferSize), maxWalEntrySize)
	lineNumber := 0
	var corruptedLines [][]byte
	var (
		newSerial     int
		newCLIVersion string
		newFeatures   map[string]struct{}
	)

	for scanner.Scan() {
		lineNumber++
		line := scanner.Bytes()
		if lineNumber == 1 {
			var header Header
			if err := json.Unmarshal(line, &header); err != nil {
				return false, fmt.Errorf("failed to parse WAL header: %w", err)
			}

			if db.Data.Lineage == "" && header.Lineage != "" {
				db.Data.Lineage = header.Lineage
			} else if db.Data.Lineage != header.Lineage {
				return false, fmt.Errorf("WAL lineage (%q) does not match state lineage (%q)", header.Lineage, db.Data.Lineage)
			}

			expectedSerial := db.Data.Serial + 1
			if header.Serial < expectedSerial {
				return false, errStaleWAL
			}
			if header.Serial > expectedSerial {
				return false, fmt.Errorf("WAL serial (%d) is ahead of expected (%d), state may be corrupted", header.Serial, expectedSerial)
			}
			newFeatures = header.Features
			newSerial = header.Serial
			newCLIVersion = header.CLIVersion
		} else {
			var entry WALEntry
			if err := json.Unmarshal(line, &entry); err != nil {
				log.Warnf(ctx, "Skipping corrupted WAL entry at %s:%d: %v", walPath, lineNumber, err)
				corruptedLines = append(corruptedLines, append([]byte(nil), line...))
				continue
			}
			if db.Data.State == nil {
				db.Data.State = make(map[string]ResourceEntry)
			}
			if entry.Value == nil {
				delete(db.Data.State, entry.Key)
				delete(db.stateIDs, entry.Key)
			} else {
				db.Data.State[entry.Key] = *entry.Value
				db.stateIDs[entry.Key] = entry.Value.ID
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return false, err
	}

	if len(corruptedLines) > 0 {
		corruptedPath := walPath + ".corrupted"
		corruptedData := bytes.Join(corruptedLines, []byte("\n"))
		if writeErr := db.walStore.WriteFile(corruptedPath, corruptedData); writeErr != nil {
			log.Warnf(ctx, "Failed to save corrupted WAL entries to %s: %v", corruptedPath, writeErr)
		} else {
			log.Warnf(ctx, "Saved %d corrupted WAL entries to %s", len(corruptedLines), corruptedPath)
		}
	}

	hasEntries := lineNumber > 1
	// Persist marker changes even without resource writes. Compare against disk,
	// because configuration may already have replaced the in-memory features.
	if lineNumber == 1 && !maps.Equal(db.persistedFeatures, newFeatures) {
		hasEntries = true
	}

	// Only advance the serial when the WAL carried entries, because the caller
	// (replayWAL) persists the new state file only in that case. A header-only
	// WAL is a deploy that started but committed nothing; advancing the serial
	// for it leaves the in-memory serial ahead of the persisted one, so the
	// next deploy writes its WAL header at serial+2 and recovery rejects it as
	// "ahead of expected". See acceptance/bundle/deploy/wal/header-only-wal.
	//
	// The CLI version moves with the serial for the same reason: it records the
	// CLI that last wrote the state, so it is only accurate once that write is
	// persisted. Without this the field keeps the version of the CLI that first
	// created the state, no matter how many times a newer CLI deploys over it.
	if hasEntries {
		db.Data.Serial = newSerial
		db.Data.CLIVersion = newCLIVersion
		db.Data.Features = newFeatures
	}

	return hasEntries, nil
}

// Finalize replays the WAL (if open for write), captures the resulting state, and resets.
// Safe to call multiple times or on an already-finalized state.
// Returns the exported state as of the end of this operation.
func (db *DeploymentState) Finalize(ctx context.Context) (resourcestate.ExportedResourcesMap, error) {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.Path == "" {
		return nil, nil
	}

	var err error

	if db.walFile != nil {
		closeErr := db.walFile.Close()
		if closeErr != nil {
			log.Warnf(ctx, "Error when closing .wal file, possibly corrupted state file: %s", closeErr)
		}
		db.walFile = nil
		err = db.replayWAL(ctx)
	} else if db.mode == WritingDeploymentHistoryOnly {
		// Stamp the header when persisting it: saved plans need a stable lineage, and
		// the last writer's CLI version must remain available for downgrade warnings.
		db.Data.Lineage = db.GetOrInitLineage()
		db.Data.StateVersion = currentStateVersion
		db.Data.CLIVersion = build.GetInfo().Version
		// replayWAL is what normally persists the file. Without one, write the tombstone here so
		// the header (lineage, state version, CLI version) still lands on disk - even when no
		// operations were recorded, since the deployment and any version this run created exist
		// either way.
		err = db.unlockedSave()
	}

	// Wait until all operations are recorded in the service.
	recorded := false
	switch db.mode {
	case ReadingFile, WritingFile:
		// File-only modes have no history to drain.
	case WritingDeploymentHistoryOnly:
		recorded = true
		if db.operationBuffer != nil {
			if drainErr := db.operationBuffer.Drain(ctx); drainErr != nil {
				err = errors.Join(err, drainErr)
				recorded = false
			}
		}
	case WritingDeploymentHistoryShadow:
		// Shadow readers take state from the file, so a rejected history write leaves nothing they
		// read; a pending observation from this run keeps the fence through adoptionPendingRecorded.
		recorded = true
		if db.operationBuffer != nil {
			// File state is already persisted, so history errors only warn.
			// The buffer bounds the wait using the staged operation count.
			if drainErr := db.operationBuffer.Drain(ctx); drainErr != nil {
				log.Warnf(ctx, "Failed to record deployment history: %s", drainErr)
			}
		}
	}

	// Drop the adoption fence only after the service accepted every operation of this run: with
	// service-backed state, a rejected write can leave an earlier pending observation in place. Only
	// this run knows what it recorded, so a WAL recovered by a later Open keeps the fence.
	historyMode := db.mode == WritingDeploymentHistoryOnly || db.mode == WritingDeploymentHistoryShadow
	if err == nil && historyMode && db.settleAdoptionProvenance(recorded) {
		err = db.unlockedSave()
	}

	state := ExportStateFromData(db.Data)

	db.reset()

	return state, err
}

// UpgradeToWrite enables writes using the history features already selected in Data.
// DMS-authoritative state writes to the service; file state opens a WAL in the store on ctx.
func (db *DeploymentState) UpgradeToWrite(ctx context.Context) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.Path == "" {
		return errors.New("internal error: DeploymentState must be opened first")
	}

	switch db.mode {
	case WritingDeploymentHistoryOnly:
		// Open already selects write mode for DMS-authoritative state.
		return nil
	case WritingFile, WritingDeploymentHistoryShadow:
		return errors.New("internal error: DeploymentState is already open for write")
	case ReadingFile:
		if _, only := db.Data.Features[FeatureDeploymentHistory]; only {
			db.mode = WritingDeploymentHistoryOnly
			return nil
		}
		db.mode = WritingFile
		if _, shadow := db.Data.Features[FeatureDeploymentHistoryShadow]; shadow {
			db.mode = WritingDeploymentHistoryShadow
		}
		db.walStore = WALStoreFromContext(ctx)
		if err := db.setupWal(); err != nil {
			db.mode = ReadingFile
			return err
		}
		return nil
	}
	return fmt.Errorf("invalid deployment state mode: %d", db.mode)
}

// setupWal opens a WAL and writes its header.
// Callers must hold db.mu.
func (db *DeploymentState) setupWal() error {
	if err := assertNoUnsupportedFeatures(db.Data.Features); err != nil {
		return err
	}

	walPath := db.Path + walSuffix
	walFile, err := db.walStore.Create(walPath)
	if err != nil {
		return err
	}
	db.walFile = walFile
	walHead := Header{
		Lineage:      db.GetOrInitLineage(),
		Serial:       db.Data.Serial + 1,
		StateVersion: currentStateVersion,
		CLIVersion:   build.GetInfo().Version,
		Features:     maps.Clone(db.Data.Features),
	}
	switch db.mode {
	case WritingDeploymentHistoryShadow:
		if walHead.Features == nil {
			walHead.Features = make(map[string]struct{})
		}
		walHead.Features[FeatureDeploymentHistoryShadow] = struct{}{}
	case WritingFile:
		walHead.Features = map[string]struct{}{}
	default:
		// Other modes preserve the existing markers.
	}
	if err := appendJSONLine(db.walFile, walHead); err != nil {
		// Remove the WAL created just above: O_EXCL means it is ours, and
		// without a header it carries nothing to recover. Leaving it makes
		// every later open fail, with recovery on the header parse and
		// without it on the unexpected WAL file.
		db.walFile.Close()
		db.walFile = nil
		_ = db.walStore.Remove(walPath)
		return fmt.Errorf("failed to write WAL header to %s: %w", walPath, err)
	}
	return nil
}

// Persist writes the current in-memory state to its file immediately, without a WAL cycle.
// Used to materialize a freshly opened state that produces no WAL entries - e.g. an empty
// migrated state - as a base file on disk, so a later write has a base and Finalize's
// header-only WAL leaves it intact.
func (db *DeploymentState) Persist() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.unlockedSave()
}

// IsOpen reports whether the state has been opened (for read or write). It lets
// callers probe the state without risking the panic in AssertOpenedForReadOrWrite,
// e.g. code paths shared with the terraform engine where the state DB is never opened.
func (db *DeploymentState) IsOpen() bool {
	return db.Path != ""
}

func (db *DeploymentState) AssertOpenedForReadOrWrite() {
	if db.Path == "" {
		panic("internal error: DeploymentState must be opened first")
	}
}

func (db *DeploymentState) AssertOpenedForRead() {
	db.AssertOpenedForReadOrWrite()
	// DMS has no separate read-only mode.
	// Planning reads DMS state while it is already in WritingDeploymentHistoryOnly.
	if db.mode.isWritable() && db.mode != WritingDeploymentHistoryOnly {
		panic("internal error: DeploymentState must be opened in read mode")
	}
}

func (db *DeploymentState) AssertOpenedForWrite() {
	db.AssertOpenedForReadOrWrite()
	if !db.mode.isWritable() {
		panic("internal error: DeploymentState must be opened in write mode")
	}
}

// ExportStateFromData extracts resource IDs and ETags from a database snapshot.
func ExportStateFromData(data Database) resourcestate.ExportedResourcesMap {
	result := make(resourcestate.ExportedResourcesMap)
	for key, entry := range data.State {
		// Match on the exact resource type, not a substring of the key, so a
		// sub-resource entry like resources.<group>.<name>.permissions is not
		// mistaken for the resource itself.
		resourceType := config.GetResourceTypeFromKey(key)

		var etag string
		if dresources.GetResourceConfig(resourceType).RequireEtag && len(entry.State) > 0 {
			var holder struct {
				Etag string `json:"etag"`
			}
			if err := json.Unmarshal(entry.State, &holder); err == nil {
				etag = holder.Etag
			}
		}

		// Persist a run's resolved job_id so read-only commands can build its
		// URL; in config it is a deploy-time-only ${resources.jobs.*.id} reference.
		var jobID int64
		if resourceType == "job_runs" && len(entry.State) > 0 {
			var holder struct {
				JobID int64 `json:"job_id"`
			}
			if err := json.Unmarshal(entry.State, &holder); err == nil {
				jobID = holder.JobID
			}
		}

		// Persist a postgres project's uid so read-only commands can build its URL.
		var uid string
		if resourceType == "postgres_projects" && len(entry.State) > 0 {
			var holder struct {
				Uid string `json:"uid"`
			}
			if err := json.Unmarshal(entry.State, &holder); err == nil {
				uid = holder.Uid
			}
		}

		result[key] = resourcestate.ResourceState{
			ID:             entry.ID,
			ETag:           etag,
			JobID:          jobID,
			Uid:            uid,
			StateSizeBytes: len(entry.State),
		}
	}
	return result
}

func (db *DeploymentState) ExportState(ctx context.Context) resourcestate.ExportedResourcesMap {
	return ExportStateFromData(db.Data)
}

// unlockedSave persists the in-memory state to db.Path by writing a temp file in
// the same directory and renaming it over the destination, so an interrupted save
// cannot leave a half-written state file behind.
//
// Writing in place would be unrecoverable: replayWAL saves the merged state and
// only then removes the WAL, and Open parses the state file before it looks at
// the WAL. A torn write would therefore leave a state file that Open rejects
// next to an intact WAL it never reads.
func (db *DeploymentState) unlockedSave() error {
	fileData := db.dataForFile()
	data, err := json.MarshalIndent(fileData, "", " ")
	if err != nil {
		return err
	}

	if err := atomicfile.Write(db.Path, data, 0o600, atomicfile.MkDir(0o755)); err != nil {
		return fmt.Errorf("failed to save resources state to %#v: %w", db.Path, err)
	}

	db.persistedFeatures = maps.Clone(fileData.Features)
	return nil
}

// Data to persist in the remote resources.json file.
func (db *DeploymentState) dataForFile() Database {
	if db.isDeploymentMetadataService() {
		header := db.Data.Header
		if header.Features == nil {
			header.Features = make(map[string]struct{})
		}
		header.Features[FeatureDeploymentHistory] = struct{}{}
		// Store a copy of the current version to ensure outdated resource state is not read.
		// Open still takes the authoritative version from the service.
		header.Serial = db.VersionID

		return Database{
			Header: header,
			State:  map[string]ResourceEntry{},
		}
	}

	return db.Data
}

func appendJSONLine(file io.Writer, obj any) error {
	data, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	_, err = file.Write(data)
	// no fsync here, not needed
	return err
}
