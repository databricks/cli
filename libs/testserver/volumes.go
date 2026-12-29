package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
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

	// UC normalizes schema and volume names to lowercase.
	volume.SchemaName = strings.ToLower(volume.SchemaName)
	volume.Name = strings.ToLower(volume.Name)
	volume.FullName = volume.CatalogName + "." + volume.SchemaName + "." + volume.Name

	if volume.StorageLocation != "" && volume.VolumeType != catalog.VolumeTypeExternal {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"CreateVolume storage_location can not be provided.")
	}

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

	defer s.LockUnlock()()

	// UC rejects a second volume with the same name, in any case (observed on AWS, 2026-12).
	if _, exists := s.Volumes[volumeKey(volume.FullName)]; exists {
		return apiError(http.StatusBadRequest, "RESOURCE_ALREADY_EXISTS",
			fmt.Sprintf("Volume '%s' already exists", volume.FullName))
	}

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
	return Response{Body: catalog.ListVolumesResponseContent{Volumes: page, NextPageToken: nextPageToken}}
}

// VolumesDelete removes the volume and what is stored under its path: the Files API no
// longer finds the volume, whatever directories were created in it.
func (s *FakeWorkspace) VolumesDelete(key string) Response {
	defer s.LockUnlock()()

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

func (s *FakeWorkspace) VolumesUpdate(req Request, fullname string) Response {
	defer s.LockUnlock()()

	existing, ok := s.Volumes[fullname]
	if !ok {
		return Response{
			StatusCode: 404,
		}
	}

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
