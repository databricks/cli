package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

// FeaturesCreate fakes POST /api/2.0/feature-engineering/features. The Feature body is sent
// directly and the map is keyed by full_name, which is also the resource id. catalog_name,
// schema_name and name are derived here because the backend derives them from full_name.
func (s *FakeWorkspace) FeaturesCreate(req Request) Response {
	defer s.LockUnlock()()

	var feature ml.Feature
	if err := json.Unmarshal(req.Body, &feature); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// UC normalizes feature names to lowercase.
	feature.FullName = strings.ToLower(feature.FullName)

	parts := strings.Split(feature.FullName, ".")
	if len(parts) != 3 {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("full_name must be a three-part name, got %q", feature.FullName),
		}
	}
	if _, exists := s.Features[feature.FullName]; exists {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			fmt.Sprintf("Feature '%s' already exists.", feature.FullName))
	}
	feature.CatalogName, feature.SchemaName, feature.Name = parts[0], parts[1], parts[2]
	feature.CreatedBy = s.CurrentUser().UserName
	feature.CreatedAt = sdktime.New(time.Unix(0, s.nowNano()).UTC())

	s.Features[feature.FullName] = feature
	return Response{
		Body: feature,
	}
}

// FeaturesUpdate fakes PATCH /api/2.0/feature-engineering/features/{full_name}. Only description
// is applied: it is the sole field the real update endpoint accepts.
func (s *FakeWorkspace) FeaturesUpdate(req Request, fullName string) Response {
	defer s.LockUnlock()()

	existing, ok := s.Features[fullName]
	if !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       fmt.Sprintf("feature %s not found", fullName),
		}
	}

	var incoming ml.Feature
	if err := json.Unmarshal(req.Body, &incoming); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	existing.Description = incoming.Description

	s.Features[fullName] = existing
	return Response{
		Body: existing,
	}
}

func (s *FakeWorkspace) FeaturesList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	parent := query.Get("catalog_name") + "." + query.Get("schema_name")
	features := listChildren(s.Features, strings.ToLower(parent)+".")
	page, token, invalid := pageByOffset(req, features, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.ListFeaturesResponse{
		Features:      page,
		NextPageToken: token,
	}}
}

// FeaturesDelete fakes DELETE /api/2.0/feature-engineering/features/{full_name}. The cloud refuses
// to delete a feature that is still materialized (AWS, 2026-12).
func (s *FakeWorkspace) FeaturesDelete(fullName string) Response {
	defer s.LockUnlock()()

	if _, ok := s.Features[fullName]; !ok {
		return Response{StatusCode: http.StatusNotFound}
	}
	n := 0
	for _, member := range s.materializedFeatures() {
		if strings.EqualFold(member.FeatureName, fullName) {
			n++
		}
	}
	if n > 0 {
		return apiError(http.StatusBadRequest, "BAD_REQUEST", fmt.Sprintf(
			"Cannot delete feature '%s' because it has %d materialized feature(s). Delete all materialized features first before deleting the feature.", fullName, n))
	}
	delete(s.Features, fullName)
	return Response{}
}
