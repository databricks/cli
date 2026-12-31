package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/databricks/databricks-sdk-go/service/database"
)

var ForceSendFields []string = []string{
	"EffectiveEnableReadableSecondaries",
	"EffectiveStopped",
	"EffectiveEnablePgNativeLogin",
}

func (s *FakeWorkspace) DatabaseInstanceCreate(req Request) Response {
	defer s.LockUnlock()()

	databaseInstance := database.DatabaseInstance{}
	err := json.Unmarshal(req.Body, &databaseInstance)
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: 400,
		}
	}

	// Instance names are unique in the workspace.
	if _, ok := s.DatabaseInstances[databaseInstance.Name]; ok {
		return Response{
			StatusCode: 409,
			Body: map[string]string{
				"error_code": "ALREADY_EXISTS",
				"message":    fmt.Sprintf("Database instance with name '%s' already exists.", databaseInstance.Name),
			},
		}
	}

	// set default fields:
	databaseInstance.Uid = s.nextUUID()
	// Available from the first read after the create (see MapGetSettled).
	databaseInstance.State = database.DatabaseInstanceStateStarting
	databaseInstance.PgVersion = "PG_VERSION_16"
	databaseInstance.EffectiveNodeCount = 1
	databaseInstance.EffectiveRetentionWindowInDays = 7
	databaseInstance.EffectiveCapacity = databaseInstance.Capacity //nolint:staticcheck // SA1019: effective_capacity is deprecated in the SDK but the API still returns it
	databaseInstance.Creator = req.Workspace.CurrentUser().UserName
	databaseInstance.CreationTime = s.now().UTC().Format(time.RFC3339)
	databaseInstance.EffectiveEnableReadableSecondaries = false
	databaseInstance.EffectiveStopped = false
	databaseInstance.EffectiveEnablePgNativeLogin = false

	databaseInstance.ForceSendFields = slices.Clone(ForceSendFields)

	s.DatabaseInstances[databaseInstance.Name] = databaseInstance

	return Response{
		Body: databaseInstance,
	}
}

// DatabaseInstanceMapGet ensures false boolean values are returned
func DatabaseInstanceMapGet(w *FakeWorkspace, collection map[string]database.DatabaseInstance, key string) Response {
	defer w.LockUnlock()()

	value, ok := collection[key]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("DatabaseInstance not found: %v", key)},
		}
	}

	value.ForceSendFields = slices.Clone(ForceSendFields)
	if value.State == database.DatabaseInstanceStateStarting {
		settled := value
		settled.State = database.DatabaseInstanceStateAvailable
		collection[key] = settled
	}

	return Response{
		Body: value,
	}
}

func (s *FakeWorkspace) DatabaseInstanceUpdate(req Request, name string) Response {
	defer s.LockUnlock()()

	// The body is the instance itself; name and update_mask are in the path and the query.
	var updated database.DatabaseInstance
	err := json.Unmarshal(req.Body, &updated)
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: 400,
		}
	}

	// Check if the instance exists
	existing, ok := s.DatabaseInstances[name]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("DatabaseInstance not found: %v", name)},
		}
	}

	// Update the instance with new values while preserving system-managed fields
	updated.Name = name
	updated.Uid = existing.Uid                   // Preserve UID
	updated.Creator = existing.Creator           // Preserve creator
	updated.CreationTime = existing.CreationTime // Preserve creation time
	updated.State = existing.State               // Preserve state

	// Set defaults for effective fields if not specified
	if updated.EffectiveNodeCount == 0 {
		updated.EffectiveNodeCount = existing.EffectiveNodeCount
	}
	if updated.EffectiveRetentionWindowInDays == 0 {
		updated.EffectiveRetentionWindowInDays = existing.EffectiveRetentionWindowInDays
	}
	//nolint:staticcheck // SA1019: effective_capacity is deprecated in the SDK but the API still returns it
	updated.EffectiveCapacity = existing.EffectiveCapacity
	if updated.Capacity != "" {
		updated.EffectiveCapacity = updated.Capacity //nolint:staticcheck // SA1019: as above
	}
	if updated.PgVersion == "" {
		updated.PgVersion = existing.PgVersion
	}

	// Set ForceSendFields to ensure consistent serialization with DatabaseInstanceMapGet
	updated.ForceSendFields = slices.Clone(ForceSendFields)

	// Update the stored instance
	s.DatabaseInstances[name] = updated

	return Response{
		Body: updated,
	}
}

func DatabaseInstanceMapDelete(req Request) Response {
	// Check if purge parameter is set to true in query parameters
	purge := req.URL.Query().Get("purge") == "true"
	if !purge {
		return Response{
			Body:       map[string]string{"message": "DELETE request must have purge=true parameter"},
			StatusCode: 400,
		}
	}

	s := req.Workspace
	defer s.LockUnlock()()

	name := req.Vars["name"]
	if _, ok := s.DatabaseInstances[name]; !ok {
		return Response{StatusCode: http.StatusNotFound}
	}
	delete(s.DatabaseInstances, name)
	delete(s.databaseRoles, name)
	return Response{}
}

func databaseInstanceList(req Request) any {
	defer req.Workspace.LockUnlock()()

	items := listChildren(req.Workspace.DatabaseInstances, "")
	page, next, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return database.ListDatabaseInstancesResponse{
		DatabaseInstances: page,
		NextPageToken:     next,
	}
}

func (s *FakeWorkspace) databaseInstanceByUID(uid string) Response {
	defer s.LockUnlock()()

	for _, instance := range s.DatabaseInstances {
		if instance.Uid == uid {
			return Response{Body: instance}
		}
	}
	return resourceNotFound[database.DatabaseInstance](uid)
}

func (s *FakeWorkspace) generateDatabaseCredential(req Request) Response {
	defer s.LockUnlock()()

	var request database.GenerateDatabaseCredentialRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if request.RequestId == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"request_id is required.")
	}
	if len(request.InstanceNames) == 0 && len(request.Claims) == 0 {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"At least one instance name or claim is required.")
	}
	for _, name := range request.InstanceNames {
		if _, ok := s.DatabaseInstances[name]; !ok {
			return resourceNotFound[database.DatabaseInstance](name)
		}
	}
	for _, claim := range request.Claims {
		for _, resource := range claim.Resources {
			_, table := s.DatabaseTables[resource.TableName]
			_, synced := s.SyncedDatabaseTables[resource.TableName]
			if !table && !synced {
				return resourceNotFound[database.DatabaseTable](resource.TableName)
			}
		}
	}
	return Response{Body: database.DatabaseCredential{
		Token:          "fake-" + s.nextUUID(),
		ExpirationTime: s.now().UTC().Add(time.Hour).Format(time.RFC3339),
	}}
}
