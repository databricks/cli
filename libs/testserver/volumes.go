package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

func (s *FakeWorkspace) VolumesCreate(req Request) Response {
	var volume catalog.VolumeInfo

	if err := json.Unmarshal(req.Body, &volume); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if volume.Name == "" {
		return *invalidName("CreateVolume", "VolumeInfo.name", quotedName(""))
	}
	if errResponse := unreachableVolumeName("CreateVolume", "VolumeInfo.name", volume.Name); errResponse != nil {
		return *errResponse
	}

	if volume.StorageLocation != "" && volume.VolumeType != catalog.VolumeTypeExternal {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"CreateVolume storage_location can not be provided.")
	}

	defer s.LockUnlock()()

	if errResponse := s.missingSchema(volume.CatalogName, volume.SchemaName); errResponse != nil {
		return *errResponse
	}

	// UC normalizes schema and volume names to lowercase.
	volume.SchemaName = strings.ToLower(volume.SchemaName)
	volume.Name = strings.ToLower(volume.Name)
	volume.FullName = volume.CatalogName + "." + volume.SchemaName + "." + volume.Name

	volume.VolumeId = s.nextUUID()
	volume.MetastoreId = TestMetastore.MetastoreId

	if volume.StorageLocation != "" {
		// Strip trailing slash to mimic UC API normalization behavior.
		volume.StorageLocation = strings.TrimRight(volume.StorageLocation, "/")
	} else {
		volume.StorageLocation = fmt.Sprintf("s3://%s/metastore/%s/volumes/%s", testMetastoreName, TestMetastore.MetastoreId, volume.VolumeId)
	}

	volume.CreatedAt = s.nowMilli()
	volume.UpdatedAt = volume.CreatedAt
	volume.CreatedBy = s.CurrentUser().UserName
	volume.Owner = s.CurrentUser().UserName

	s.Volumes[volumeKey(volume.FullName)] = volume

	// Register the volume path as a directory so that fs cp works without
	// requiring an explicit mkdir.
	volumePath := volumeRootPath(volume)
	s.directories[volumePath] = workspace.ObjectInfo{
		ObjectType: "DIRECTORY",
		Path:       volumePath,
	}

	return Response{
		Body: volume,
	}
}

func (s *FakeWorkspace) VolumesList(req Request) Response {
	// UC distinguishes omitted names from empty ones when loading prompt choices.
	query := req.URL.Query()
	var missing []string
	for _, field := range []string{"catalog_name", "schema_name"} {
		if !query.Has(field) {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Missing required fields: "+strings.Join(missing, ", "))
	}
	catalogName, schemaName := query.Get("catalog_name"), query.Get("schema_name")
	if catalogName == "" || schemaName == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			`name "" is not a valid name`)
	}

	defer s.LockUnlock()()
	page, nextPageToken, invalid := pageUC(req, s.Volumes,
		func(volume catalog.VolumeInfo) bool {
			return inUCSchema(volume.CatalogName, volume.SchemaName, catalogName, schemaName)
		})
	if invalid != nil {
		return *invalid
	}
	// UC validates max_results before it looks the schema up.
	if errResponse := s.missingSchema(catalogName, schemaName); errResponse != nil {
		return *errResponse
	}
	return Response{Body: catalog.ListVolumesResponseContent{Volumes: page, NextPageToken: nextPageToken}}
}

// VolumesGet reads the volume stored under key.
func (s *FakeWorkspace) VolumesGet(key string) Response {
	defer s.LockUnlock()()

	if errResponse := s.missingVolumeSchema(key); errResponse != nil {
		return *errResponse
	}
	volume, ok := s.Volumes[key]
	if !ok {
		return ucDoesNotExist("RESOURCE_DOES_NOT_EXIST", "Volume", key)
	}
	return Response{Body: volume}
}

// missingVolumeSchema is UC's 404 for a volume full name whose schema doesn't exist, which UC
// reports before it looks the volume up, and nil when the schema exists. The fake has no nested
// schemas, so the schema is the second part, and a volume name may keep the dots after it. The
// caller must hold the lock.
func (s *FakeWorkspace) missingVolumeSchema(fullName string) *Response {
	parts := strings.SplitN(fullName, ".", 3)
	return s.missingSchema(parts[0], parts[1])
}

// VolumesDelete removes the volume and what is stored under its path: the Files API no
// longer finds the volume, whatever directories were created in it.
func (s *FakeWorkspace) VolumesDelete(key string) Response {
	defer s.LockUnlock()()

	if errResponse := s.missingVolumeSchema(key); errResponse != nil {
		return *errResponse
	}
	if _, ok := s.Volumes[key]; !ok {
		return Response{StatusCode: 404}
	}
	s.removeVolume(key)
	return Response{}
}

// removeVolume deletes the volume stored under key, its grants and the paths below its root.
// Dropping an external volume keeps its data in cloud storage, which the fake doesn't model:
// registering the location again starts empty here. The caller must hold the lock.
func (s *FakeWorkspace) removeVolume(key string) {
	s.removePathsUnder(volumeRootPath(s.Volumes[key]))
	delete(s.Grants, grantsKey("volume", s.Volumes[key].FullName))
	s.changeMetadata("volume", s.Volumes[key].FullName, "", false)
	delete(s.Volumes, key)
}

// moveVolumePaths moves the paths below a renamed volume's root (renamed itself, or through its
// schema or catalog) to its new root. The caller must hold the lock.
func (s *FakeWorkspace) moveVolumePaths(oldRoot, newRoot string) {
	for p, entry := range s.files {
		if isAtOrUnder(p, oldRoot) {
			delete(s.files, p)
			entry.Info.Path = newRoot + strings.TrimPrefix(p, oldRoot)
			s.files[entry.Info.Path] = entry
		}
	}
	for p, info := range s.directories {
		if isAtOrUnder(p, oldRoot) {
			delete(s.directories, p)
			info.Path = newRoot + strings.TrimPrefix(p, oldRoot)
			s.directories[info.Path] = info
		}
	}
}

func volumeRootPath(volume catalog.VolumeInfo) string {
	return fmt.Sprintf("/Volumes/%s/%s/%s", volume.CatalogName, volume.SchemaName, volume.Name)
}

// volumeKey is the key a volume is stored under. UC looks a full name up case-insensitively
// (checked on AWS: a volume re-keyed as main.s.MyVolume is still read at that path).
func volumeKey(fullName string) string {
	return strings.ToLower(fullName)
}

// malformedVolumeName is UC's 400 for a volume full name of fewer than three parts or with an
// empty part, which it rejects before it looks the volume up, and nil for any other name. UC
// quotes the name only when it has a dot, since it parses a one-part name to an empty
// placeholder, which it leaves out.
func malformedVolumeName(rpc, fullName string) *Response {
	parts := strings.Split(fullName, ".")
	if len(parts) >= 3 && !slices.Contains(parts, "") {
		return nil
	}
	preview := ""
	if strings.Contains(fullName, ".") {
		preview = quotedName(fullName)
	}
	return invalidName(rpc, rpc+".full_name_arg", preview)
}

// unreachableVolumeName is UC's 400 for a volume name, on create or rename, that would leave the
// volume's full name with an empty part, such as ".files", and nil for any other name and for an
// empty one, which an update that keeps the name sends. field is the request field that holds
// the name. UC rejects every name with a period, a space, a slash or a control character, but
// tests name volumes after values with periods, such as a user's email address, so the fake
// rejects only the names whose volume malformedVolumeName would make it unable to look up.
func unreachableVolumeName(rpc, field, name string) *Response {
	if name == "" || !slices.Contains(strings.Split(name, "."), "") {
		return nil
	}
	return invalidName(rpc, field, quotedName(name))
}

// invalidName is UC's 400 for a name it rejects in its request validation, which names the RPC
// and the proto field, such as VolumeInfo.name, then the name as preview shows it, if at all.
func invalidName(rpc, field, preview string) *Response {
	message := "Invalid input: RPC " + rpc + " Field managedcatalog.volume." + field + ": name"
	if preview != "" {
		message += " " + preview
	}
	response := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
		message+" is not a valid name. Valid names cannot contain spaces, periods, forward slashes, or control characters.")
	return &response
}

// quotedName is a name as UC's invalid-name message quotes it, without escaping.
func quotedName(name string) string {
	return `"` + name + `"`
}

// VolumesUpdate validates the request before it looks the volume up, as UC's UpdateVolume does.
func (s *FakeWorkspace) VolumesUpdate(req Request, fullname string) Response {
	defer s.LockUnlock()()

	fields, errResponse := parseUCUpdate(req.Body, "UpdateVolume")
	if errResponse != nil {
		return *errResponse
	}

	var request catalog.UpdateVolumeRequestContent

	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if errResponse := unreachableVolumeName("UpdateVolume", "UpdateVolume.new_name", request.NewName); errResponse != nil {
		return *errResponse
	}
	if errResponse := s.missingVolumeSchema(fullname); errResponse != nil {
		return *errResponse
	}

	existing, ok := s.Volumes[fullname]
	if !ok {
		return Response{
			StatusCode: 404,
		}
	}

	applyUpdatedFields(&existing, request, fields)

	if request.NewName != "" {
		delete(s.Volumes, fullname)
		oldRoot := volumeRootPath(existing)
		oldFullName := existing.FullName
		// UC lowercases the new name, as on create.
		existing.Name = strings.ToLower(request.NewName)
		existing.FullName = existing.CatalogName + "." + existing.SchemaName + "." + existing.Name
		s.moveVolumePaths(oldRoot, volumeRootPath(existing))
		s.moveGrants("volume", oldFullName, existing.FullName)
		s.changeMetadata("volume", oldFullName, existing.FullName, false)
	}

	existing.UpdatedAt = s.nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName

	s.Volumes[volumeKey(existing.FullName)] = existing
	return Response{
		Body: existing,
	}
}
