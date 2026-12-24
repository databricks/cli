package testserver

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/softwareartifacts"
)

// Artifact lookups follow the case-insensitive UC convention of the other fakes.
// The exact error messages are local fixtures.
type fakeSoftwareArtifact struct {
	artifact softwareartifacts.SoftwareArtifact
	versions map[string]softwareartifacts.SoftwareArtifactVersion
}

// Images are pushed through the registry, outside the software artifacts API.
func newSoftwareArtifacts() map[string]fakeSoftwareArtifact {
	artifacts := make(map[string]fakeSoftwareArtifact)
	for _, name := range []string{"main.default.worker", "main.default.trainer"} {
		artifact := softwareartifacts.SoftwareArtifact{
			Name:  "software-artifacts/" + name,
			Owner: "builders",
		}
		versions := make(map[string]softwareartifacts.SoftwareArtifactVersion)
		for _, image := range []struct {
			digest string
			tags   []string
		}{
			{digest: "sha256:" + strings.Repeat("a", 64), tags: []string{"v1"}},
			{digest: "sha256:" + strings.Repeat("b", 64), tags: []string{"v2", "latest"}},
		} {
			versions[image.digest] = softwareartifacts.SoftwareArtifactVersion{
				Name:   artifact.Name + "/versions/" + image.digest,
				Digest: image.digest,
				Tags:   image.tags,
			}
		}
		artifacts[name] = fakeSoftwareArtifact{artifact: artifact, versions: versions}
	}
	return artifacts
}

func softwareArtifactPage[T any](req Request, items []T) ([]T, string, *Response) {
	size, _ := strconv.Atoi(req.URL.Query().Get("page_size"))
	if size < 0 || size > 50 {
		resp := apiError(400, "INVALID_PARAMETER_VALUE", "page_size must be from 0 to 50")
		return nil, "", &resp
	}
	if size == 0 {
		size = 50
	}
	return pageAtOffset(req, items, size)
}

func listSoftwareArtifacts(req Request) any {
	schema, ok := strings.CutPrefix(req.URL.Query().Get("parent"), "schemas/")
	if !ok || strings.Count(schema, ".") != 1 {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Expected schemas/catalog.schema")
	}
	s := req.Workspace
	defer s.LockUnlock()()
	items := listChildren(s.softwareArtifacts, strings.ToLower(schema)+".")
	page, next, invalid := softwareArtifactPage(req, items)
	if invalid != nil {
		return *invalid
	}
	resp := softwareartifacts.ListSoftwareArtifactsResponse{NextPageToken: next}
	for _, item := range page {
		resp.SoftwareArtifacts = append(resp.SoftwareArtifacts, item.artifact)
	}
	return resp
}

var softwareArtifactTag = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$")
})

func softwareArtifact(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	name := req.Vars["artifact"]
	key := strings.ToLower(name)
	item, ok := s.softwareArtifacts[key]
	if !ok {
		return ucDoesNotExist("NOT_FOUND", "Software artifact", name)
	}
	if req.Method == http.MethodDelete {
		if len(item.versions) > 0 && req.URL.Query().Get("force") != "true" {
			return apiError(400, "FAILED_PRECONDITION", "Software artifact has versions")
		}
		delete(s.softwareArtifacts, key)
		return Response{}
	}
	return item.artifact
}

func softwareArtifactVersions(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	name := req.Vars["artifact"]
	item, ok := s.softwareArtifacts[strings.ToLower(name)]
	if !ok {
		return ucDoesNotExist("NOT_FOUND", "Software artifact", name)
	}
	if req.Method == http.MethodPost {
		var body softwareartifacts.ResolveSoftwareArtifactVersionRequest
		if err := json.Unmarshal(req.Body, &body); err != nil ||
			!softwareArtifactTag().MatchString(body.Alias) {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid image tag")
		}
		for _, v := range item.versions {
			if slices.Contains(v.Tags, body.Alias) {
				return softwareartifacts.ResolveSoftwareArtifactVersionResponse{
					SoftwareArtifactVersion: &v,
				}
			}
		}
		return ucDoesNotExist("NOT_FOUND", "Image tag", body.Alias)
	}

	if digest := req.Vars["digest"]; digest != "" {
		version, ok := item.versions[digest]
		if !ok {
			return ucDoesNotExist("NOT_FOUND", "Software artifact version", digest)
		}
		if req.Method == http.MethodDelete {
			delete(item.versions, digest)
			return Response{}
		}
		return version
	}

	page, next, invalid := softwareArtifactPage(req, listChildren(item.versions, ""))
	if invalid != nil {
		return *invalid
	}
	return softwareartifacts.ListSoftwareArtifactVersionsResponse{
		SoftwareArtifactVersions: page,
		NextPageToken:            next,
	}
}
