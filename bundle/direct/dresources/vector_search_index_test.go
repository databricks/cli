package dresources

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVectorSearchIndexCreateRecordsAssociatedEndpoint(t *testing.T) {
	for _, test := range []struct {
		name          string
		indexEndpoint string
		liveEndpoint  string
		wantEndpoint  string
	}{
		{
			name:          "index response identifies the associated endpoint",
			indexEndpoint: "original-endpoint",
			wantEndpoint:  "original-endpoint",
		},
		{
			name:         "index response omits endpoint ID",
			liveEndpoint: "live-endpoint",
			wantEndpoint: "live-endpoint",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			client := mocks.NewMockWorkspaceClient(t)
			resource := (&ResourceVectorSearchIndex{}).New(client.WorkspaceClient)
			state := &VectorSearchIndexState{}
			state.Name = "main.default.index"
			state.EndpointName = "endpoint"
			client.GetMockVectorSearchIndexesAPI().EXPECT().
				CreateIndex(ctx, state.CreateVectorIndexRequest).
				Return(&vectorsearch.VectorIndex{Name: state.Name, EndpointName: state.EndpointName, EndpointId: test.indexEndpoint}, nil).Once()
			if test.indexEndpoint == "" {
				client.GetMockVectorSearchEndpointsAPI().EXPECT().
					GetEndpointByEndpointName(ctx, "endpoint").
					Return(&vectorsearch.EndpointInfo{Id: test.liveEndpoint}, nil).Once()
			}
			id, remote, err := resource.DoCreate(ctx, state)
			require.NoError(t, err)
			assert.Equal(t, state.Name, id)
			assert.Equal(t, test.wantEndpoint, state.EndpointUuid)
			assert.Equal(t, test.wantEndpoint, remote.EndpointUuid)

			client.GetMockVectorSearchIndexesAPI().EXPECT().
				GetIndexByIndexName(ctx, state.Name).
				Return(&vectorsearch.VectorIndex{Name: state.Name, EndpointName: state.EndpointName, EndpointId: test.indexEndpoint, Status: &vectorsearch.VectorIndexStatus{Ready: true}}, nil).Once()
			waited, err := resource.WaitAfterCreate(ctx, id, state)
			require.NoError(t, err)
			assert.Equal(t, test.wantEndpoint, waited.EndpointUuid)

			client.GetMockVectorSearchIndexesAPI().EXPECT().
				GetIndexByIndexName(ctx, state.Name).
				Return(&vectorsearch.VectorIndex{Name: state.Name, EndpointName: state.EndpointName, EndpointId: test.indexEndpoint}, nil).Once()
			client.GetMockVectorSearchEndpointsAPI().EXPECT().
				GetEndpointByEndpointName(ctx, state.EndpointName).
				Return(&vectorsearch.EndpointInfo{Id: "replacement-endpoint"}, nil).Once()
			current, err := resource.DoRead(ctx, id)
			require.NoError(t, err)
			change := &ChangeDesc{Old: state.EndpointUuid}
			require.NoError(t, resource.OverrideChangeDesc(ctx, structpath.MustParsePath("endpoint_uuid"), change, current))
			assert.Equal(t, deployplan.Recreate, change.Action)
		})
	}
}

func TestVectorSearchIndexReadsLiveEndpointUUID(t *testing.T) {
	for _, test := range []struct {
		name          string
		indexEndpoint string
		liveEndpoint  string
		endpointError error
		wantAction    deployplan.ActionType
	}{
		{
			name:          "index has its original endpoint ID",
			indexEndpoint: "original-endpoint",
			liveEndpoint:  "replacement-endpoint",
			wantAction:    deployplan.Recreate,
		},
		{
			name:         "index response omits endpoint ID",
			liveEndpoint: "replacement-endpoint",
			wantAction:   deployplan.Recreate,
		},
		{
			name:          "endpoint is missing",
			indexEndpoint: "original-endpoint",
			endpointError: apierr.ErrResourceDoesNotExist,
			wantAction:    deployplan.Recreate,
		},
		{
			name:          "endpoint lookup is forbidden",
			indexEndpoint: "original-endpoint",
			endpointError: apierr.ErrPermissionDenied,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			client := mocks.NewMockWorkspaceClient(t)
			resource := (&ResourceVectorSearchIndex{}).New(client.WorkspaceClient)
			client.GetMockVectorSearchIndexesAPI().EXPECT().
				GetIndexByIndexName(ctx, "main.default.index").
				Return(&vectorsearch.VectorIndex{
					Name:         "main.default.index",
					EndpointName: "endpoint",
					EndpointId:   test.indexEndpoint,
				}, nil).Once()
			var endpoint *vectorsearch.EndpointInfo
			if test.endpointError == nil {
				endpoint = &vectorsearch.EndpointInfo{Id: test.liveEndpoint}
			}
			client.GetMockVectorSearchEndpointsAPI().EXPECT().
				GetEndpointByEndpointName(ctx, "endpoint").
				Return(endpoint, test.endpointError).Once()

			remote, err := resource.DoRead(ctx, "main.default.index")
			if errors.Is(test.endpointError, apierr.ErrPermissionDenied) {
				require.ErrorIs(t, err, test.endpointError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.indexEndpoint, remote.EndpointId)
			assert.Equal(t, test.liveEndpoint, remote.EndpointUuid)

			change := &ChangeDesc{Old: "original-endpoint"}
			require.NoError(t, resource.OverrideChangeDesc(ctx, structpath.MustParsePath("endpoint_uuid"), change, remote))
			assert.Equal(t, test.wantAction, change.Action)

			change = &ChangeDesc{}
			require.NoError(t, resource.OverrideChangeDesc(ctx, structpath.MustParsePath("endpoint_uuid"), change, remote))
			assert.Equal(t, deployplan.Skip, change.Action)
		})
	}
}

func TestVectorSearchIndexMissingRemoteDoesNotReportEndpointReplacement(t *testing.T) {
	resource := &ResourceVectorSearchIndex{}
	change := &ChangeDesc{Old: "original-endpoint"}
	require.NoError(t, resource.OverrideChangeDesc(t.Context(), structpath.MustParsePath("endpoint_uuid"), change, nil))
	assert.Equal(t, deployplan.Skip, change.Action)
	assert.Equal(t, "remote index missing", change.Reason)
}

// TestVectorSearchIndexAllSDKFieldsAreClassified guards against a future SDK
// bump silently adding a field that the planner classifies as Update. The
// resource has no update API and intentionally omits DoUpdate, so any
// unclassified field would surface as a deploy-time framework error
// ("resource does not support update action but plan produced update"). This
// test catches the gap at unit-test time instead.
func TestVectorSearchIndexAllSDKFieldsAreClassified(t *testing.T) {
	config := GetResourceConfig("vector_search_indexes")
	require.NotNil(t, config)

	classified := map[string]bool{}
	for _, field := range config.RecreateOnChanges {
		classified[field.Field.String()] = true
	}
	// provided_id_fields also recreate on local changes, so they are classified.
	for _, field := range config.ProvidedIDFields {
		classified[field.Field.String()] = true
	}
	for _, field := range config.IgnoreRemoteChanges {
		classified[field.Field.String()] = true
	}

	sdkType := reflect.TypeFor[vectorsearch.CreateVectorIndexRequest]()
	for field := range sdkType.Fields() {
		jsonTag := field.Tag.Get("json")
		if jsonTag == "" || jsonTag == "-" {
			continue
		}
		jsonTag = strings.TrimSuffix(jsonTag, ",omitempty")
		assert.Truef(t, classified[jsonTag],
			"field %q is not declared in vector_search_indexes.yml; "+
				"vector_search_indexes has no update API, so every SDK field must be in "+
				"recreate_on_changes, provided_id_fields or ignore_remote_changes",
			jsonTag,
		)
	}
}
