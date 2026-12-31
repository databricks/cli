package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func (s *FakeWorkspace) MaterializedFeaturesCreate(req Request) Response {
	var feature ml.MaterializedFeature
	if err := json.Unmarshal(req.Body, &feature); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}

	defer s.LockUnlock()()

	feature = populateMaterializationSetMember(s, feature, "")
	s.MaterializedFeatures[feature.MaterializedFeatureId] = feature
	return Response{Body: feature}
}

// Read set members from their sets so updates and deletions are immediately visible.
func (s *FakeWorkspace) materializedFeatures() []ml.MaterializedFeature {
	features := listChildren(s.MaterializedFeatures, "")
	for _, set := range listChildren(s.MaterializationSets, "") {
		features = append(features, set.MaterializedFeatures...)
	}
	return features
}

func (s *FakeWorkspace) MaterializedFeaturesGet(id string) Response {
	defer s.LockUnlock()()

	for _, feature := range s.materializedFeatures() {
		if feature.MaterializedFeatureId == id {
			return Response{Body: feature}
		}
	}
	return resourceNotFound[ml.MaterializedFeature](id)
}

func (s *FakeWorkspace) MaterializedFeaturesDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.MaterializedFeatures[id]; ok {
		delete(s.MaterializedFeatures, id)
		return Response{}
	}

	for setID, set := range s.MaterializationSets {
		targets := materializationSetDeletionTargets(set.MaterializedFeatures)
		for _, target := range targets {
			i := slices.IndexFunc(target, func(member ml.MaterializedFeature) bool {
				return member.MaterializedFeatureId == id
			})
			if i < 0 {
				continue
			}
			// Only the first member can be deleted directly. The rest cascade with it.
			if i > 0 {
				return apiError(http.StatusBadRequest, "BAD_REQUEST", fmt.Sprintf(
					"Cannot delete online materialization of feature '%s'. "+
						"If this feature has an offline materialization, "+
						"please delete that instead.", target[i].FeatureName))
			}

			removed := map[string]bool{}
			for _, member := range target {
				removed[member.MaterializedFeatureId] = true
			}
			failures := materializationSetTeardownFailures(targets, removed)
			if len(failures) > 0 {
				// The direct target comes before any members that cascade with it.
				failure := failures[0]
				return apiError(http.StatusInternalServerError, failure.ErrorCode, failure.Message)
			}
			// A concurrent GET may still be reading the old slice.
			kept := make([]ml.MaterializedFeature, 0, len(set.MaterializedFeatures)-len(target))
			for _, member := range set.MaterializedFeatures {
				if !removed[member.MaterializedFeatureId] {
					kept = append(kept, member)
				}
			}
			// The set remains readable even after its last member is deleted.
			set.MaterializedFeatures = kept
			s.MaterializationSets[setID] = set
			return Response{}
		}
	}
	return resourceNotFound[ml.MaterializedFeature](id)
}

func (s *FakeWorkspace) MaterializedFeaturesList(req Request) Response {
	defer s.LockUnlock()()

	// The list refuses a call without feature_name, and a page_size above 200, though the API docs
	// make feature_name optional and allow 1000 (AWS, 2026-12).
	if req.URL.Query().Get("feature_name") == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"feature_name is required when listing materialized features.")
	}
	if size, err := strconv.Atoi(req.URL.Query().Get("page_size")); err == nil && size > 200 {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			fmt.Sprintf("ListMaterializedFeatures page size must be between 1 and 200, got: %d", size))
	}

	features := s.materializedFeatures()
	// UC names are case-insensitive, as the feature GET and the refused feature delete treat them.
	if name := req.URL.Query().Get("feature_name"); name != "" {
		features = slices.DeleteFunc(features, func(f ml.MaterializedFeature) bool {
			return !strings.EqualFold(f.FeatureName, name)
		})
	}
	page, token, invalid := pageByOffset(req, features, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.ListMaterializedFeaturesResponse{
		MaterializedFeatures: page,
		NextPageToken:        token,
	}}
}
