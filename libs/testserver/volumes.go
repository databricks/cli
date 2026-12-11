package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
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

	// UC normalizes schema and volume names to lowercase.
	volume.SchemaName = strings.ToLower(volume.SchemaName)
	volume.Name = strings.ToLower(volume.Name)
	volume.FullName = volume.CatalogName + "." + volume.SchemaName + "." + volume.Name

	if volume.StorageLocation != "" && volume.VolumeType != catalog.VolumeTypeExternal {
		return Response{
			StatusCode: 400,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "CreateVolume storage_location can not be provided.",
			},
		}
	}

	volume.VolumeId = nextUUID()

	if volume.StorageLocation != "" {
		// Strip trailing slash to mimic UC API normalization behavior.
		volume.StorageLocation = strings.TrimRight(volume.StorageLocation, "/")
	} else {
		volume.StorageLocation = fmt.Sprintf("s3://%s/metastore/%s/volumes/%s", testMetastoreName, TestMetastore.MetastoreId, volume.VolumeId)
	}

	volume.CreatedAt = nowMilli()
	volume.UpdatedAt = volume.CreatedAt
	volume.CreatedBy = s.CurrentUser().UserName
	volume.Owner = s.CurrentUser().UserName

	defer s.LockUnlock()()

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

// removeVolume deletes the volume stored under key and the paths below its root. Dropping an
// external volume keeps its data in cloud storage, which the fake doesn't model: registering the
// location again starts empty here. The caller must hold the lock.
func (s *FakeWorkspace) removeVolume(key string) {
	s.removePathsUnder(volumeRootPath(s.Volumes[key]))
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

// isVolumeRoot reports whether p, clean and absolute, is /Volumes/<catalog>/<schema>/<volume>.
func isVolumeRoot(p string) bool {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	return len(parts) == 4 && parts[0] == "Volumes"
}

// volumeRootOf returns the volume root of a path split into its parts, at least
// ["Volumes", catalog, schema, volume].
func volumeRootOf(parts []string) string {
	return "/" + path.Join(parts[:4]...)
}

func volumeRootPath(volume catalog.VolumeInfo) string {
	return fmt.Sprintf("/Volumes/%s/%s/%s", volume.CatalogName, volume.SchemaName, volume.Name)
}

// missingVolume returns the Files API's answer for a path at or inside /Volumes/<catalog>/<schema>/<volume>
// when that volume's root doesn't exist (never created, or deleted). The caller must hold the lock.
//
// Tests also make a volume root without UC, with a Files API mkdir of the root itself, which is
// why the root's directory decides and that mkdir doesn't call this.
func (s *FakeWorkspace) missingVolume(filePath string) (Response, bool) {
	parts := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	if len(parts) < 4 || parts[0] != "Volumes" {
		return Response{}, false
	}
	if _, ok := s.directories[volumeRootOf(parts)]; ok {
		return Response{}, false
	}
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "NOT_FOUND",
			"message":    fmt.Sprintf("Volume '%s' does not exist.", strings.Join(parts[1:4], ".")),
		},
	}, true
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
		// UC lowercases the new name, as on create.
		existing.Name = strings.ToLower(request.NewName)
		existing.FullName = existing.CatalogName + "." + existing.SchemaName + "." + existing.Name
		s.moveVolumePaths(oldRoot, volumeRootPath(existing))
	}

	existing.UpdatedAt = nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName

	s.Volumes[volumeKey(existing.FullName)] = existing
	return Response{
		Body: existing,
	}
}

// VolumesList returns the volumes in a schema, in one page. Like UC, it fails for a schema that
// does not exist.
func (s *FakeWorkspace) VolumesList(req Request) Response {
	defer s.LockUnlock()()

	catalogName := req.URL.Query().Get("catalog_name")
	// Stored lowercased, see VolumesCreate.
	schemaName := strings.ToLower(req.URL.Query().Get("schema_name"))
	if _, ok := s.Schemas[catalogName+"."+schemaName]; !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       map[string]string{"error_code": "SCHEMA_DOES_NOT_EXIST", "message": fmt.Sprintf("Schema '%s.%s' does not exist.", catalogName, schemaName)},
		}
	}
	result := catalog.ListVolumesResponseContent{Volumes: []catalog.VolumeInfo{}}
	for _, key := range slices.Sorted(maps.Keys(s.Volumes)) {
		if volume := s.Volumes[key]; volume.CatalogName == catalogName && volume.SchemaName == schemaName {
			result.Volumes = append(result.Volumes, volume)
		}
	}
	return Response{Body: result}
}
