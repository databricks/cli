package testserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/marketplace"
)

const (
	marketplaceDatabricksProviderID = "3f6a1c2e-7b5d-4e8f-9a01-b2c3d4e5f601"
	marketplaceExampleProviderID    = "3f6a1c2e-7b5d-4e8f-9a01-b2c3d4e5f602"
	marketplaceTaxiListingID        = "8d2b4f6a-1c3e-4a5b-8c7d-9e0f1a2b3c01"
	marketplaceForecastListingID    = "8d2b4f6a-1c3e-4a5b-8c7d-9e0f1a2b3c02"
	marketplaceWeatherListingID     = "8d2b4f6a-1c3e-4a5b-8c7d-9e0f1a2b3c03"
	marketplaceFootTrafficListingID = "8d2b4f6a-1c3e-4a5b-8c7d-9e0f1a2b3c04"
)

// marketplaceProviders are the providers that the marketplace of every workspace lists. A
// consumer can't add one, so the fake serves only these.
var marketplaceProviders = []marketplace.ProviderInfo{
	{
		Id:                   marketplaceDatabricksProviderID,
		Name:                 "Databricks",
		Description:          "Sample datasets for getting started.",
		BusinessContactEmail: "marketplace@databricks.test",
		CompanyWebsiteLink:   "https://databricks.test",
		PrivacyPolicyLink:    "https://databricks.test/privacy",
		TermOfServiceLink:    "https://databricks.test/terms",
		IsFeatured:           true,
	},
	{
		Id:                   marketplaceExampleProviderID,
		Name:                 "Example Data",
		BusinessContactEmail: "sales@example.test",
		PrivacyPolicyLink:    "https://example.test/privacy",
		TermOfServiceLink:    "https://example.test/terms",
	},
}

// marketplaceListing is a listing that the marketplace of every workspace lists, with the
// fulfillments and the content that a consumer previews before installing it.
type marketplaceListing struct {
	id           string
	name         string
	providerID   string
	listingType  marketplace.ListingType
	fulfillments []marketplace.ListingFulfillment
	content      []marketplace.SharedDataObject
}

// marketplaceListings holds two standard listings, which a consumer installs without requesting
// access first, and two personalized ones, which a consumer requests access to first.
var marketplaceListings = []marketplaceListing{
	{
		id:          marketplaceTaxiListingID,
		name:        "NYC Taxi Trips",
		providerID:  marketplaceDatabricksProviderID,
		listingType: marketplace.ListingTypeStandard,
		// The share reaches consumers on Databricks and, through open sharing, anywhere else.
		fulfillments: []marketplace.ListingFulfillment{
			{
				ListingId:       marketplaceTaxiListingID,
				FulfillmentType: marketplace.FulfillmentTypeInstall,
				RecipientType:   marketplace.DeltaSharingRecipientTypeDeltaSharingRecipientTypeDatabricks,
				ShareInfo:       &marketplace.ShareInfo{Name: "nyc_taxi_trips", Type: marketplace.ListingShareTypeFull},
			},
			{
				ListingId:       marketplaceTaxiListingID,
				FulfillmentType: marketplace.FulfillmentTypeInstall,
				RecipientType:   marketplace.DeltaSharingRecipientTypeDeltaSharingRecipientTypeOpen,
				ShareInfo:       &marketplace.ShareInfo{Name: "nyc_taxi_trips", Type: marketplace.ListingShareTypeFull},
			},
		},
		content: []marketplace.SharedDataObject{
			{Name: "nyc_taxi_trips.trips", DataObjectType: "TABLE"},
			{Name: "nyc_taxi_trips.zones", DataObjectType: "TABLE"},
		},
	},
	{
		id:          marketplaceWeatherListingID,
		name:        "Daily Weather",
		providerID:  marketplaceExampleProviderID,
		listingType: marketplace.ListingTypeStandard,
		fulfillments: []marketplace.ListingFulfillment{{
			ListingId:       marketplaceWeatherListingID,
			FulfillmentType: marketplace.FulfillmentTypeInstall,
			RecipientType:   marketplace.DeltaSharingRecipientTypeDeltaSharingRecipientTypeDatabricks,
			ShareInfo:       &marketplace.ShareInfo{Name: "daily_weather", Type: marketplace.ListingShareTypeSample},
		}},
		content: []marketplace.SharedDataObject{
			{Name: "daily_weather.observations", DataObjectType: "TABLE"},
		},
	},
	{
		id:          marketplaceForecastListingID,
		name:        "Retail Sales Forecasts",
		providerID:  marketplaceExampleProviderID,
		listingType: marketplace.ListingTypePersonalized,
		fulfillments: []marketplace.ListingFulfillment{{
			ListingId:       marketplaceForecastListingID,
			FulfillmentType: marketplace.FulfillmentTypeRequestAccess,
			RecipientType:   marketplace.DeltaSharingRecipientTypeDeltaSharingRecipientTypeDatabricks,
		}},
		content: []marketplace.SharedDataObject{
			{Name: "retail_forecasts", DataObjectType: "SCHEMA"},
		},
	},
	{
		id:          marketplaceFootTrafficListingID,
		name:        "Store Foot Traffic",
		providerID:  marketplaceExampleProviderID,
		listingType: marketplace.ListingTypePersonalized,
		fulfillments: []marketplace.ListingFulfillment{{
			ListingId:       marketplaceFootTrafficListingID,
			FulfillmentType: marketplace.FulfillmentTypeRequestAccess,
			RecipientType:   marketplace.DeltaSharingRecipientTypeDeltaSharingRecipientTypeDatabricks,
		}},
		content: []marketplace.SharedDataObject{
			{Name: "store_foot_traffic", DataObjectType: "SCHEMA"},
		},
	},
}

// findMarketplaceListing finds a listing of the catalog, or else a published listing of the
// caller's provider profiles (marketplace_listings.go).
func (s *FakeWorkspace) findMarketplaceListing(id string) (marketplaceListing, bool) {
	i := slices.IndexFunc(marketplaceListings, func(l marketplaceListing) bool { return l.id == id })
	if i < 0 {
		return s.publishedMarketplaceListing(id)
	}
	return marketplaceListings[i], true
}

// marketplaceListingRemoved is the API's 404 of a listing that doesn't reach a consumer.
func marketplaceListingRemoved(id string) Response {
	return marketplaceNotFound(fmt.Sprintf("Listing %s has been removed by the provider. This operation cannot be performed.", id))
}

func MarketplaceProvidersList(req Request) Response {
	providers := marketplaceProviders
	if req.URL.Query().Get("is_featured") == "true" {
		providers = slices.DeleteFunc(slices.Clone(providers), func(p marketplace.ProviderInfo) bool { return !p.IsFeatured })
	}
	page, nextPageToken, invalid := pageByOffset(req, providers, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: marketplace.ListProvidersResponse{Providers: page, NextPageToken: nextPageToken}}
}

func findMarketplaceProvider(id string) (marketplace.ProviderInfo, bool) {
	i := slices.IndexFunc(marketplaceProviders, func(p marketplace.ProviderInfo) bool { return p.Id == id })
	if i < 0 {
		return marketplace.ProviderInfo{}, false
	}
	return marketplaceProviders[i], true
}

func MarketplaceProvidersGet(id string) Response {
	provider, ok := findMarketplaceProvider(id)
	if !ok {
		return marketplaceProviderNotFound(id)
	}
	return Response{Body: marketplace.GetProviderResponse{Provider: &provider}}
}

// MarketplaceProvidersBatchGet returns the providers that the ids query parameters name, in
// their order, and leaves out an ID that names no provider. `consumer-providers batch-get`
// has no flag for ids yet, so only a raw request, such as `databricks api get`, sends them.
func MarketplaceProvidersBatchGet(req Request) Response {
	var response marketplace.BatchGetProvidersResponse
	for _, id := range req.URL.Query()["ids"] {
		if provider, ok := findMarketplaceProvider(id); ok {
			response.Providers = append(response.Providers, provider)
		}
	}
	return Response{Body: response}
}

func (s *FakeWorkspace) MarketplaceFulfillmentsList(req Request, listingID string) Response {
	listing, ok := s.findMarketplaceListing(listingID)
	if !ok {
		return marketplaceListingRemoved(listingID)
	}
	page, nextPageToken, invalid := pageByOffset(req, listing.fulfillments, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: marketplace.ListFulfillmentsResponse{Fulfillments: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) MarketplaceListingContentGet(req Request, listingID string) Response {
	listing, ok := s.findMarketplaceListing(listingID)
	if !ok {
		// The API's content words its not-found unlike the other consumer calls.
		return marketplaceNotFound(fmt.Sprintf("Listing %s not found", listingID))
	}
	page, nextPageToken, invalid := pageByOffset(req, listing.content, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: marketplace.GetListingContentMetadataResponse{SharedDataObjects: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) MarketplaceInstallationsCreate(req Request, listingID string) Response {
	listing, ok := s.findMarketplaceListing(listingID)
	if !ok {
		return marketplaceListingRemoved(listingID)
	}
	var request marketplace.CreateInstallationRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	installation := marketplace.InstallationDetail{
		Id:            nextUUID(),
		ListingId:     listing.id,
		ListingName:   listing.name,
		CatalogName:   request.CatalogName,
		ShareName:     request.ShareName,
		RecipientType: request.RecipientType,
		InstalledOn:   req.nowMilli(),
		Status:        marketplace.InstallationStatusInstalled,
	}
	if request.RepoDetail != nil {
		installation.RepoName = request.RepoDetail.RepoName
		installation.RepoPath = request.RepoDetail.RepoPath
	}

	defer s.LockUnlock()()

	// A consumer installs a personalized listing only once its provider fulfilled the
	// consumer's personalization request (MarketplacePersonalizationRequestUpdate). The
	// error's code and text are the fake's own, not checked against the real API.
	fulfilled := slices.ContainsFunc(s.marketplacePersonalizationRequests(req, listing.id), func(request marketplace.PersonalizationRequest) bool {
		return request.Status == marketplace.PersonalizationRequestStatusFulfilled
	})
	if listing.listingType == marketplace.ListingTypePersonalized && !fulfilled {
		return Response{
			StatusCode: http.StatusForbidden,
			Body: map[string]string{
				"error_code": "PERMISSION_DENIED",
				"message":    "Listing " + listing.id + " is personalized and has no fulfilled personalization request.",
			},
		}
	}

	s.MarketplaceInstallations[installation.Id] = installation
	return Response{Body: marketplace.Installation{Installation: &installation}}
}

// marketplaceInstallations returns the installations of the listing that listingID names, or
// of every listing for an empty listingID, in the order of their IDs.
func (s *FakeWorkspace) marketplaceInstallations(listingID string) []marketplace.InstallationDetail {
	var installations []marketplace.InstallationDetail
	for _, id := range slices.Sorted(maps.Keys(s.MarketplaceInstallations)) {
		if installation := s.MarketplaceInstallations[id]; listingID == "" || installation.ListingId == listingID {
			installations = append(installations, installation)
		}
	}
	return installations
}

func (s *FakeWorkspace) MarketplaceInstallationsList(req Request) Response {
	defer s.LockUnlock()()
	page, nextPageToken, invalid := pageByOffset(req, s.marketplaceInstallations(""), "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: marketplace.ListAllInstallationsResponse{Installations: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) MarketplaceListingInstallationsList(req Request, listingID string) Response {
	if _, ok := s.findMarketplaceListing(listingID); !ok {
		return marketplaceListingRemoved(listingID)
	}
	defer s.LockUnlock()()
	page, nextPageToken, invalid := pageByOffset(req, s.marketplaceInstallations(listingID), "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: marketplace.ListInstallationsResponse{Installations: page, NextPageToken: nextPageToken}}
}

// MarketplaceInstallationsUpdate looks up the installation, and then, as the API does, the
// listing only to rotate the token. So it updates an installation whose listing no longer
// reaches the consumer, unless it rotates the token.
func (s *FakeWorkspace) MarketplaceInstallationsUpdate(req Request, listingID, installationID string) Response {
	var request marketplace.UpdateInstallationRequest
	var named struct {
		Installation map[string]json.RawMessage `json:"installation"`
	}
	if err := errors.Join(json.Unmarshal(req.Body, &request), json.Unmarshal(req.Body, &named)); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}
	// findMarketplaceListing takes the lock to read the caller's own listings, so it runs
	// before the lock is held.
	_, listingFound := s.findMarketplaceListing(listingID)

	defer s.LockUnlock()()
	installation, ok := s.MarketplaceInstallations[installationID]
	if !ok || installation.ListingId != listingID {
		return marketplaceNotFound(fmt.Sprintf("Installation id %s is not found", installationID))
	}
	if request.RotateToken && !listingFound {
		return marketplaceListingRemoved(listingID)
	}

	// The server sets the ID, the listing, the install time and the status, so an update
	// writes only the fields that a consumer chooses and that its installation names, as a
	// token rotation names none. The fake issues no Delta Sharing tokens, so rotate_token
	// changes nothing.
	maps.DeleteFunc(named.Installation, func(name string, _ json.RawMessage) bool {
		return !slices.Contains([]string{"catalog_name", "share_name", "recipient_type", "repo_name", "repo_path"}, name)
	})
	applyUpdatedFields(&installation, request.Installation, named.Installation)
	s.MarketplaceInstallations[installationID] = installation
	return Response{Body: marketplace.UpdateInstallationResponse{Installation: &installation}}
}

// MarketplaceInstallationsDelete looks up the listing before the installation, as the API
// does, so it can't delete an installation of a listing that no longer reaches the consumer.
func (s *FakeWorkspace) MarketplaceInstallationsDelete(listingID, installationID string) Response {
	if _, ok := s.findMarketplaceListing(listingID); !ok {
		return marketplaceListingRemoved(listingID)
	}
	defer s.LockUnlock()()
	installation, ok := s.MarketplaceInstallations[installationID]
	if !ok || installation.ListingId != listingID {
		return marketplaceNotFound(fmt.Sprintf("Installation Id %s is not found.", installationID))
	}
	delete(s.MarketplaceInstallations, installationID)
	return Response{}
}

func (s *FakeWorkspace) MarketplacePersonalizationRequestsCreate(req Request, listingID string) Response {
	listing, ok := s.findMarketplaceListing(listingID)
	if !ok {
		return marketplaceListingRemoved(listingID)
	}
	var request marketplace.CreatePersonalizationRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	consumer := s.MeUser(req.Token)
	now := req.nowMilli()
	personalizationRequest := marketplace.PersonalizationRequest{
		Id:               nextUUID(),
		ListingId:        listing.id,
		ListingName:      listing.name,
		ProviderId:       listing.providerID,
		IntendedUse:      request.IntendedUse,
		Comment:          request.Comment,
		IsFromLighthouse: request.IsFromLighthouse,
		RecipientType:    request.RecipientType,
		ContactInfo: &marketplace.ContactInfo{
			FirstName: request.FirstName,
			LastName:  request.LastName,
			Company:   request.Company,
			Email:     consumer.UserName,
		},
		// The consumer's metastore, in the region of the metastore summary.
		MetastoreId:    TestMetastore.MetastoreId,
		ConsumerRegion: marketplace.RegionInfo{Cloud: "aws", Region: "us-west-2"},
		Status:         marketplace.PersonalizationRequestStatusNew,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	defer s.LockUnlock()()
	// A consumer has at most one personalization request for a listing.
	if existing := s.marketplacePersonalizationRequests(req, listing.id); len(existing) > 0 {
		message := fmt.Sprintf("User %s has an outstanding request with status %s for listing %s", consumer.Id, existing[0].Status, listing.id)
		if existing[0].Status == marketplace.PersonalizationRequestStatusFulfilled {
			message = fmt.Sprintf("User %s request for listing %s has already been fulfilled", consumer.Id, listing.id)
		}
		return marketplaceError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS", message)
	}
	s.MarketplacePersonalizationRequests[personalizationRequest.Id] = personalizationRequest
	return Response{Body: marketplace.CreatePersonalizationRequestResponse{Id: personalizationRequest.Id}}
}

// marketplacePersonalizationRequests returns the caller's personalization requests for the
// listing that listingID names, or for every listing for an empty listingID, in the order of
// their IDs. A request's contact email is always its consumer's, which create sets.
func (s *FakeWorkspace) marketplacePersonalizationRequests(req Request, listingID string) []marketplace.PersonalizationRequest {
	consumer := s.MeUser(req.Token).UserName
	var requests []marketplace.PersonalizationRequest
	for _, id := range slices.Sorted(maps.Keys(s.MarketplacePersonalizationRequests)) {
		request := s.MarketplacePersonalizationRequests[id]
		if request.ContactInfo.Email == consumer && (listingID == "" || request.ListingId == listingID) {
			requests = append(requests, request)
		}
	}
	return requests
}

func (s *FakeWorkspace) MarketplacePersonalizationRequestsGet(req Request, listingID string) Response {
	if _, ok := s.findMarketplaceListing(listingID); !ok {
		return marketplaceListingRemoved(listingID)
	}
	defer s.LockUnlock()()
	return Response{Body: marketplace.GetPersonalizationRequestResponse{PersonalizationRequests: s.marketplacePersonalizationRequests(req, listingID)}}
}

func (s *FakeWorkspace) MarketplacePersonalizationRequestsList(req Request) Response {
	defer s.LockUnlock()()
	page, nextPageToken, invalid := pageByOffset(req, s.marketplacePersonalizationRequests(req, ""), "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: marketplace.ListAllPersonalizationRequestsResponse{PersonalizationRequests: page, NextPageToken: nextPageToken}}
}
