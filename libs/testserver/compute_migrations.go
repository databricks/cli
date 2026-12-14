package testserver

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/computemigrations"
)

// computeMigrationAgentSteps maps each state in which a migration waits for the migration
// agent to the state the agent leaves it in. The fake's agent finishes between two requests,
// so a get finds the migration one step further.
var computeMigrationAgentSteps = map[computemigrations.MigrationState]computemigrations.MigrationState{
	computemigrations.MigrationStatePlanningPending:      computemigrations.MigrationStateTranslationReady,
	computemigrations.MigrationStateRevisionPending:      computemigrations.MigrationStateTranslationReady,
	computemigrations.MigrationStateValidationScheduling: computemigrations.MigrationStateMigrationReview,
	computemigrations.MigrationStateMigrationPending:     computemigrations.MigrationStateMigrationComplete,
}

var computeMigrationTerminalStates = []computemigrations.MigrationState{
	computemigrations.MigrationStateCancelled,
	computemigrations.MigrationStateFailed,
	computemigrations.MigrationStateMigrationComplete,
	computemigrations.MigrationStateNotSupported,
}

// ComputeMigrationCreate creates a migration in PLANNING_PENDING. A request_id that an earlier
// create sent returns the migration that it created.
func (s *FakeWorkspace) ComputeMigrationCreate(req Request) Response {
	var request computemigrations.Migration
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "Invalid request body: "+err.Error())
	}
	if request.AssetType == "" || request.AssetUri == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "asset_type and asset_uri are required")
	}

	defer s.LockUnlock()()

	// The API deduplicates a request_id for at least 24 hours, so a retry gets the migration
	// back even once it is deleted.
	requestID := req.URL.Query().Get("request_id")
	if id, ok := s.ComputeMigrationRequests[requestID]; ok {
		if migration, ok := s.ComputeMigrations[id]; ok {
			return Response{Body: migration}
		}
		return Response{Body: s.DeletedComputeMigrations[id]}
	}

	// A migration holds its asset until it ends without migrating it, or is deleted.
	for _, other := range s.ComputeMigrations {
		holds := !slices.Contains(computeMigrationTerminalStates, other.State) ||
			other.State == computemigrations.MigrationStateMigrationComplete
		if other.AssetType == request.AssetType && other.AssetUri == request.AssetUri && holds {
			return apiError(http.StatusConflict, "ALREADY_EXISTS", "Asset "+request.AssetUri+" has migration "+other.MigrationId)
		}
	}

	userID, _ := strconv.ParseInt(s.CurrentUser().Id, 10, 64)
	migration := computemigrations.Migration{
		MigrationId:   nextUUID(),
		AssetType:     request.AssetType,
		AssetUri:      request.AssetUri,
		AutoApprove:   request.AutoApprove,
		RunValidation: request.RunValidation,
		BakingConfig:  request.BakingConfig,
		CreateTime:    sdktime.New(time.Unix(0, nowNano()).UTC()),
		Initiator: &computemigrations.MigrationInitiator{
			Role:   computemigrations.MigrationInitiatorRoleWorkspaceAdmin,
			UserId: userID,
		},
	}
	transitionComputeMigration(&migration, computemigrations.MigrationStatePlanningPending, "")
	s.ComputeMigrations[migration.MigrationId] = migration
	if requestID != "" {
		s.ComputeMigrationRequests[requestID] = migration.MigrationId
	}
	return Response{Body: migration}
}

// ComputeMigrationGet returns a migration after the agent's next step, if it waits for one.
func (s *FakeWorkspace) ComputeMigrationGet(id string) Response {
	defer s.LockUnlock()()

	migration, ok := s.ComputeMigrations[id]
	if !ok {
		return computeMigrationNotFound(id)
	}
	if next, ok := computeMigrationAgentSteps[migration.State]; ok {
		// auto_approve skips the translation review.
		if next == computemigrations.MigrationStateTranslationReady && migration.AutoApprove {
			next = afterTranslationReview(migration)
		}
		transitionComputeMigration(&migration, next, "")
		s.ComputeMigrations[id] = migration
	}
	return Response{Body: migration}
}

// ComputeMigrationList lists the migrations in the order of their ID. It reads them as they
// are, without the agent's next step, as the API reads them from a cache.
func (s *FakeWorkspace) ComputeMigrationList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	var migrations []computemigrations.Migration
	for _, id := range slices.Sorted(maps.Keys(s.ComputeMigrations)) {
		migration := s.ComputeMigrations[id]
		if assetType := query.Get("asset_type"); assetType != "" && string(migration.AssetType) != assetType {
			continue
		}
		if states := query["states"]; len(states) > 0 && !slices.Contains(states, string(migration.State)) {
			continue
		}
		migrations = append(migrations, migration)
	}
	page, nextPageToken, invalid := pageByOffset(req, migrations, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: computemigrations.ListMigrationsResponse{Migrations: page, NextPageToken: nextPageToken}}
}

// ComputeMigrationAct applies an action of a review gate, such as approveTranslation, or
// cancel, which the request's path ends with.
func (s *FakeWorkspace) ComputeMigrationAct(req Request, id, action string) Response {
	var request struct {
		Etag               string `json:"etag"`
		AdditionalFeedback string `json:"additional_feedback"`
		RejectionReason    string `json:"rejection_reason"`
		CancellationReason string `json:"cancellation_reason"`
	}
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "Invalid request body: "+err.Error())
	}

	defer s.LockUnlock()()

	migration, ok := s.ComputeMigrations[id]
	if !ok {
		return computeMigrationNotFound(id)
	}
	if request.Etag != "" && request.Etag != migration.Etag {
		return computeMigrationEtagMismatch(id)
	}

	var gate, next computemigrations.MigrationState
	switch action {
	case "approveTranslation":
		gate, next = computemigrations.MigrationStateTranslationReady, afterTranslationReview(migration)
	case "rejectTranslation":
		gate, next = computemigrations.MigrationStateTranslationReady, computemigrations.MigrationStateRevisionPending
	case "approveExecution":
		gate, next = computemigrations.MigrationStateMigrationReview, computemigrations.MigrationStateMigrationPending
	case "rejectExecution":
		gate, next = computemigrations.MigrationStateMigrationReview, computemigrations.MigrationStateRevisionPending
	case "cancel":
		if slices.Contains(computeMigrationTerminalStates, migration.State) {
			return apiError(http.StatusBadRequest, "FAILED_PRECONDITION", "Migration "+id+" already ended in "+string(migration.State))
		}
		gate, next = migration.State, computemigrations.MigrationStateCancelled
	}
	if migration.State != gate {
		return apiError(http.StatusBadRequest, "FAILED_PRECONDITION", "Migration "+id+" is in "+string(migration.State)+", not in "+string(gate))
	}
	if next == computemigrations.MigrationStateRevisionPending && request.RejectionReason == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "rejection_reason is required")
	}

	transitionComputeMigration(&migration, next, cmp.Or(request.AdditionalFeedback, request.RejectionReason, request.CancellationReason))
	s.ComputeMigrations[id] = migration
	return Response{Body: migration}
}

// ComputeMigrationDelete deletes a migration, which hides it from every method but a create
// that repeats its request_id and frees its asset, and returns it.
func (s *FakeWorkspace) ComputeMigrationDelete(req Request, id string) Response {
	defer s.LockUnlock()()

	migration, ok := s.ComputeMigrations[id]
	if !ok {
		return computeMigrationNotFound(id)
	}
	if etag := req.URL.Query().Get("etag"); etag != "" && etag != migration.Etag {
		return computeMigrationEtagMismatch(id)
	}
	delete(s.ComputeMigrations, id)
	s.DeletedComputeMigrations[id] = migration
	return Response{Body: migration}
}

// afterTranslationReview is the state a migration enters once its translation is approved.
func afterTranslationReview(migration computemigrations.Migration) computemigrations.MigrationState {
	if migration.RunValidation {
		return computemigrations.MigrationStateValidationScheduling
	}
	return computemigrations.MigrationStateMigrationReview
}

// transitionComputeMigration moves a migration to state, records the move in its history, and
// gives it a new etag.
func transitionComputeMigration(migration *computemigrations.Migration, state computemigrations.MigrationState, comment string) {
	migration.State = state
	migration.StateHistory = append(migration.StateHistory, computemigrations.MigrationStateTransition{
		State:          state,
		TransitionTime: sdktime.New(time.Unix(0, nowNano()).UTC()),
		UserComment:    comment,
	})
	version, _ := strconv.Atoi(migration.Etag)
	migration.Etag = strconv.Itoa(version + 1)
}

func computeMigrationNotFound(id string) Response {
	return apiError(http.StatusNotFound, "NOT_FOUND", "Migration "+id+" does not exist")
}

func computeMigrationEtagMismatch(id string) Response {
	return apiError(http.StatusConflict, "ABORTED", "The etag does not match the current version of migration "+id)
}
