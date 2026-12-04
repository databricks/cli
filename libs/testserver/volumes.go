package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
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

	volume, ok := s.Volumes[key]
	if !ok {
		return Response{StatusCode: 404}
	}
	delete(s.Volumes, key)

	root := volumeRootPath(volume)
	for p := range s.files {
		if p == root || strings.HasPrefix(p, root+"/") {
			delete(s.files, p)
		}
	}
	for p := range s.directories {
		if p == root || strings.HasPrefix(p, root+"/") {
			delete(s.directories, p)
		}
	}
	return Response{}
}

func volumeRootPath(volume catalog.VolumeInfo) string {
	return fmt.Sprintf("/Volumes/%s/%s/%s", volume.CatalogName, volume.SchemaName, volume.Name)
}

// missingVolume returns the Files API's answer for a path inside /Volumes/<catalog>/<schema>/<volume>
// when that volume's root doesn't exist (never created, or deleted). The caller must hold the lock.
//
// Tests also make a volume root without UC, with a Files API mkdir of the root itself, which is
// why the root's directory decides and a path at the root is not checked.
func (s *FakeWorkspace) missingVolume(filePath string) (Response, bool) {
	parts := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	if len(parts) < 5 || parts[0] != "Volumes" {
		return Response{}, false
	}
	if _, ok := s.directories["/"+path.Join(parts[:4]...)]; ok {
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
		// UC lowercases the new name, as on create.
		existing.Name = strings.ToLower(request.NewName)
		existing.FullName = existing.CatalogName + "." + existing.SchemaName + "." + existing.Name
	}

	existing.UpdatedAt = nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName

	s.Volumes[volumeKey(existing.FullName)] = existing
	return Response{
		Body: existing,
	}
}
