package testserver

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/marketplace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listingCreateBody(summary, assets string) string {
	return `{"listing": {"summary": {` + summary + `}, "detail": {"assets": [` + assets + `]}}}`
}

// The acceptance tests under acceptance/sdkgo/*-listings cover what the listings APIs
// return; this covers the listings that the API refuses.
func TestMarketplaceProviderListingCreate_Validates(t *testing.T) {
	const published = `"name": "n", "provider_id": "p", "listingType": "STANDARD", "status": "PUBLISHED", "setting": {"visibility": "PUBLIC"}`
	const share = `"share": {"name": "s", "type": "FULL"}`
	const gitRepo = `"git_repo": {"git_repo_url": "https://example.test/repo.git"}`
	tests := []struct {
		name    string
		summary string
		assets  string
		message string
	}{
		{
			name:    "no name",
			summary: `"provider_id": "p", "status": "DRAFT", "setting": {"visibility": "PUBLIC"}`,
			message: "Listing summary.name is required",
		},
		{
			name:    "no provider",
			summary: `"name": "n", "status": "DRAFT", "setting": {"visibility": "PUBLIC"}`,
			message: "Listing summary.provider_id is required",
		},
		{
			name:    "no listing type",
			summary: `"name": "n", "provider_id": "p", "status": "DRAFT", "setting": {"visibility": "PUBLIC"}`,
			message: "Listing summary.listingType is required",
		},
		{
			name:    "no visibility",
			summary: `"name": "n", "provider_id": "p", "listingType": "STANDARD", "status": "DRAFT"`,
			message: "Listing summary.setting.visibility is required",
		},
		{
			name:    "no assets outside a draft",
			summary: `"name": "n", "provider_id": "p", "listingType": "STANDARD", "status": "PENDING", "setting": {"visibility": "PUBLIC"}`,
			message: "Listing detail.assets is required unless the listing is a DRAFT",
		},
		{
			name:    "a share and a Git repo",
			summary: published + ", " + share + ", " + gitRepo,
			assets:  `"ASSET_TYPE_NOTEBOOK"`,
			message: "A listing cannot have both summary.share and summary.git_repo",
		},
		{
			name:    "a published table without a share",
			summary: published,
			assets:  `"ASSET_TYPE_DATA_TABLE", "ASSET_TYPE_APP"`,
			message: "A published STANDARD listing requires summary.share, or summary.git_repo for notebooks and Git repos",
		},
		{
			name:    "a published table in a Git repo",
			summary: published + ", " + gitRepo,
			assets:  `"ASSET_TYPE_DATA_TABLE"`,
			message: "A published STANDARD listing requires summary.share, or summary.git_repo for notebooks and Git repos",
		},
		{
			name:    "a region, which the server sets",
			summary: `"name": "n", "provider_id": "p", "listingType": "STANDARD", "status": "DRAFT", "setting": {"visibility": "PUBLIC"}, "provider_region": {"cloud": "aws", "region": "us-west-2"}`,
			message: "Listing id and summary.provider_region are not allowed in create requests",
		},
		{
			name:    "a published app and MCP server without a share",
			summary: published,
			assets:  `"ASSET_TYPE_APP", "ASSET_TYPE_MCP"`,
		},
		{
			name:    "a published notebook in a Git repo",
			summary: published + ", " + gitRepo,
			assets:  `"ASSET_TYPE_NOTEBOOK"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workspace := NewFakeWorkspace("http://test", "dbapi123")
			body := listingCreateBody(tt.summary, tt.assets)
			response := workspace.MarketplaceProviderListingCreate(Request{Body: []byte(body)})
			if tt.message == "" {
				assert.Equal(t, 0, response.StatusCode)
				assert.Len(t, workspace.MarketplaceListings, 1)
				return
			}
			assert.Equal(t, http.StatusBadRequest, response.StatusCode)
			assert.Equal(t, map[string]string{"error_code": "INVALID_PARAMETER_VALUE", "message": tt.message}, response.Body)
			assert.Empty(t, workspace.MarketplaceListings)
		})
	}
}

// The consumer APIs that the catalog backs reach the caller's listings once they are published.
func TestMarketplaceInstallationsCreate_InstallsPublishedListings(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	const summary = `"name": "Ocean", "provider_id": "p", "listingType": "STANDARD", "setting": {"visibility": "PUBLIC"}, "share": {"name": "ocean", "type": "FULL"}`
	published := workspace.MarketplaceProviderListingCreate(Request{Body: []byte(listingCreateBody(summary+`, "status": "PUBLISHED"`, `"ASSET_TYPE_DATA_TABLE"`))})
	require.Equal(t, 0, published.StatusCode)
	publishedID := published.Body.(marketplace.CreateListingResponse).ListingId
	draft := workspace.MarketplaceProviderListingCreate(Request{Body: []byte(listingCreateBody(summary+`, "status": "DRAFT"`, ""))})
	require.Equal(t, 0, draft.StatusCode)
	draftID := draft.Body.(marketplace.CreateListingResponse).ListingId

	response := workspace.MarketplaceInstallationsCreate(Request{Body: []byte(`{"catalog_name": "ocean"}`)}, publishedID)
	require.Equal(t, 0, response.StatusCode)
	assert.Equal(t, "Ocean", response.Body.(marketplace.Installation).Installation.ListingName)

	response = workspace.MarketplaceFulfillmentsList(Request{URL: &url.URL{}}, publishedID)
	require.Equal(t, 0, response.StatusCode)
	assert.Equal(t, []marketplace.ListingFulfillment{{
		ListingId:       publishedID,
		FulfillmentType: marketplace.FulfillmentTypeInstall,
		RecipientType:   marketplace.DeltaSharingRecipientTypeDeltaSharingRecipientTypeDatabricks,
		ShareInfo:       &marketplace.ShareInfo{Name: "ocean", Type: marketplace.ListingShareTypeFull},
	}}, response.Body.(marketplace.ListFulfillmentsResponse).Fulfillments)

	assert.Equal(t, http.StatusNotFound, workspace.MarketplaceInstallationsCreate(Request{Body: []byte(`{}`)}, draftID).StatusCode)
}
