package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/marketplace"
)

// The Marketplace listings, as their provider and as a consumer see them. The provider APIs
// serve the listings of the caller's provider profiles. The consumer APIs serve the catalog
// that the marketplace of every workspace lists (marketplace_consumer.go), and then each of
// the caller's listings once it is published, public or private, since the fake's one
// caller is a member of every exchange. The fake has no provider profiles or shares, so the
// provider ID and the share that a listing names are not checked.

// listingInvalid is the 400 of a listing that the API refuses. The messages are the fake's
// own, not checked against the real API.
func listingInvalid(message string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body:       map[string]string{"error_code": "INVALID_PARAMETER_VALUE", "message": message},
	}
}

// validateListing returns the 400 of a listing that lacks a field the API requires, or
// that has both a share and a Git repo.
func validateListing(listing marketplace.Listing) *Response {
	summary := listing.Summary
	var message string
	switch {
	case summary.Name == "":
		message = "Listing summary.name is required"
	case summary.ProviderId == "":
		message = "Listing summary.provider_id is required"
	case summary.ListingType == "":
		message = "Listing summary.listingType is required"
	case summary.Setting == nil || summary.Setting.Visibility == "":
		message = "Listing summary.setting.visibility is required"
	case summary.Status != marketplace.ListingStatusDraft && (listing.Detail == nil || len(listing.Detail.Assets) == 0):
		message = "Listing detail.assets is required unless the listing is a DRAFT"
	case summary.Share != nil && summary.GitRepo != nil:
		message = "A listing cannot have both summary.share and summary.git_repo"
	case summary.Status == marketplace.ListingStatusPublished && summary.ListingType == marketplace.ListingTypeStandard &&
		summary.Share == nil && !publishesWithoutShare(summary, listing.Detail.Assets):
		message = "A published STANDARD listing requires summary.share, or summary.git_repo for notebooks and Git repos"
	default:
		return nil
	}
	errResponse := listingInvalid(message)
	return &errResponse
}

// publishesWithoutShare reports whether a standard listing publishes without a share: one
// of apps and MCP servers needs none, and one of notebooks and Git repos can name a Git
// repo instead.
func publishesWithoutShare(summary marketplace.ListingSummary, assets []marketplace.AssetType) bool {
	return assetsWithin(assets, marketplace.AssetTypeAssetTypeApp, marketplace.AssetTypeAssetTypeMcp) ||
		(summary.GitRepo != nil && assetsWithin(assets, marketplace.AssetTypeAssetTypeNotebook, marketplace.AssetTypeAssetTypeGitRepo))
}

func assetsWithin(assets []marketplace.AssetType, allowed ...marketplace.AssetType) bool {
	return !slices.ContainsFunc(assets, func(asset marketplace.AssetType) bool { return !slices.Contains(allowed, asset) })
}

func parseListingRequest(req Request, out any) *Response {
	if err := json.Unmarshal(req.Body, out); err != nil {
		return &Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}
	return nil
}

// marketplaceListingsWhere returns the listings that keep holds, in the order of their IDs,
// which is the order in which they were created.
func (s *FakeWorkspace) marketplaceListingsWhere(keep func(marketplace.Listing) bool) []marketplace.Listing {
	var listings []marketplace.Listing
	for _, id := range slices.Sorted(maps.Keys(s.MarketplaceListings)) {
		if keep(s.MarketplaceListings[id]) {
			listings = append(listings, s.MarketplaceListings[id])
		}
	}
	return listings
}

func (s *FakeWorkspace) MarketplaceProviderListingCreate(req Request) Response {
	var request marketplace.CreateListingRequest
	if errResponse := parseListingRequest(req, &request); errResponse != nil {
		return *errResponse
	}
	listing := request.Listing
	if errResponse := validateListing(listing); errResponse != nil {
		return *errResponse
	}
	if listing.Id != "" || listing.Summary.ProviderRegion != nil {
		return listingInvalid("Listing id and summary.provider_region are not allowed in create requests")
	}

	// The server sets the ID and who made the listing when.
	now := req.nowMilli()
	user := userForToken(req.Token).UserName
	listing.Id = nextUUID()
	listing.Summary.CreatedAt, listing.Summary.CreatedBy = now, user
	listing.Summary.UpdatedAt, listing.Summary.UpdatedBy = now, user

	defer s.LockUnlock()()
	s.MarketplaceListings[listing.Id] = listing
	return Response{Body: marketplace.CreateListingResponse{ListingId: listing.Id}}
}

func (s *FakeWorkspace) MarketplaceProviderListingGet(id string) Response {
	defer s.LockUnlock()()
	listing, ok := s.MarketplaceListings[id]
	if !ok {
		return resourceNotFound[marketplace.Listing](id)
	}
	return Response{Body: marketplace.GetListingResponse{Listing: &listing}}
}

func (s *FakeWorkspace) MarketplaceProviderListingList(req Request) Response {
	defer s.LockUnlock()()
	all := s.marketplaceListingsWhere(func(marketplace.Listing) bool { return true })
	page, nextPageToken, errResponse := pageByOffset(req, all, "page_size")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: marketplace.GetListingsResponse{Listings: page, NextPageToken: nextPageToken}}
}

// MarketplaceProviderListingUpdate replaces the stored listing with the request's, which
// holds the fields that don't change too, and keeps the fields that the server sets.
func (s *FakeWorkspace) MarketplaceProviderListingUpdate(req Request, id string) Response {
	var request marketplace.UpdateListingRequest
	if errResponse := parseListingRequest(req, &request); errResponse != nil {
		return *errResponse
	}
	listing := request.Listing
	if errResponse := validateListing(listing); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()
	stored, ok := s.MarketplaceListings[id]
	if !ok {
		return resourceNotFound[marketplace.Listing](id)
	}
	if listing.Summary.ListingType != stored.Summary.ListingType {
		return listingInvalid("Listing type cannot be changed after the listing is created")
	}
	listing.Id = id
	listing.Summary.ProviderRegion = stored.Summary.ProviderRegion
	listing.Summary.CreatedAt, listing.Summary.CreatedBy = stored.Summary.CreatedAt, stored.Summary.CreatedBy
	listing.Summary.UpdatedAt, listing.Summary.UpdatedBy = req.nowMilli(), userForToken(req.Token).UserName
	s.MarketplaceListings[id] = listing
	return Response{Body: marketplace.UpdateListingResponse{Listing: &listing}}
}

func (s *FakeWorkspace) MarketplaceProviderListingDelete(id string) Response {
	defer s.LockUnlock()()
	if _, ok := s.MarketplaceListings[id]; !ok {
		return resourceNotFound[marketplace.Listing](id)
	}
	delete(s.MarketplaceListings, id)
	return Response{}
}

// Only a published listing reaches consumers.
func listingPublished(listing marketplace.Listing) bool {
	return listing.Summary.Status == marketplace.ListingStatusPublished
}

// apiListing returns the catalog's listing as the consumer APIs serve it: published, public,
// and with the share of its first fulfillment that names one. Each listing of the catalog
// shares tables.
func (l marketplaceListing) apiListing() marketplace.Listing {
	listing := marketplace.Listing{
		Id: l.id,
		Summary: marketplace.ListingSummary{
			Name:        l.name,
			ProviderId:  l.providerID,
			ListingType: l.listingType,
			Status:      marketplace.ListingStatusPublished,
			Setting:     &marketplace.ListingSetting{Visibility: marketplace.VisibilityPublic},
		},
		Detail: &marketplace.ListingDetail{Assets: []marketplace.AssetType{marketplace.AssetTypeAssetTypeDataTable}},
	}
	if i := slices.IndexFunc(l.fulfillments, func(f marketplace.ListingFulfillment) bool { return f.ShareInfo != nil }); i >= 0 {
		share := *l.fulfillments[i].ShareInfo
		listing.Summary.Share = &share
	}
	return listing
}

// publishedMarketplaceListing returns the caller's listing with the ID as a catalog entry, so
// the consumer APIs that read the catalog (installations, fulfillments, personalization
// requests) serve it too, or false while it isn't published. A consumer installs a standard
// listing from its share or Git repo, and requests access to a personalized one. The fake
// has no shares, so the listing has no content.
func (s *FakeWorkspace) publishedMarketplaceListing(id string) (marketplaceListing, bool) {
	defer s.LockUnlock()()
	listing, ok := s.MarketplaceListings[id]
	if !ok || !listingPublished(listing) {
		return marketplaceListing{}, false
	}
	fulfillment := marketplace.ListingFulfillment{
		ListingId:       id,
		FulfillmentType: marketplace.FulfillmentTypeRequestAccess,
		RecipientType:   marketplace.DeltaSharingRecipientTypeDeltaSharingRecipientTypeDatabricks,
	}
	if listing.Summary.ListingType == marketplace.ListingTypeStandard {
		fulfillment.FulfillmentType = marketplace.FulfillmentTypeInstall
		fulfillment.ShareInfo = listing.Summary.Share
		fulfillment.RepoInfo = listing.Summary.GitRepo
	}
	return marketplaceListing{
		id:           id,
		name:         listing.Summary.Name,
		providerID:   listing.Summary.ProviderId,
		listingType:  listing.Summary.ListingType,
		fulfillments: []marketplace.ListingFulfillment{fulfillment},
	}, true
}

// consumerListings returns the listings that reach the caller as a consumer: the catalog,
// then the caller's published listings, in the order in which they were created.
func (s *FakeWorkspace) consumerListings() []marketplace.Listing {
	var listings []marketplace.Listing
	for _, listing := range marketplaceListings {
		listings = append(listings, listing.apiListing())
	}
	return append(listings, s.marketplaceListingsWhere(listingPublished)...)
}

func (s *FakeWorkspace) findConsumerListing(id string) (marketplace.Listing, bool) {
	listings := s.consumerListings()
	i := slices.IndexFunc(listings, func(listing marketplace.Listing) bool { return listing.Id == id })
	if i < 0 {
		return marketplace.Listing{}, false
	}
	return listings[i], true
}

// consumerListingFilter returns whether a listing matches the filters in the query of a list
// or a search. The fake doesn't filter by assets, categories, provider IDs or tags, which
// the commands have no flags for.
func consumerListingFilter(query url.Values) func(marketplace.Listing) bool {
	return func(listing marketplace.Listing) bool {
		isFree := listing.Detail.Cost == marketplace.CostFree
		isPrivate := listing.Summary.Setting.Visibility == marketplace.VisibilityPrivate
		switch {
		case query.Get("is_free") == "true" && !isFree:
			return false
		case query.Get("is_private_exchange") == "true" && !isPrivate:
			return false
		// Databricks picks the staff picks, and it picked none of the fake's listings.
		case query.Get("is_staff_pick") == "true":
			return false
		}
		return true
	}
}

func (s *FakeWorkspace) MarketplaceConsumerListingGet(id string) Response {
	defer s.LockUnlock()()
	listing, ok := s.findConsumerListing(id)
	if !ok {
		return resourceNotFound[marketplace.Listing](id)
	}
	return Response{Body: marketplace.GetListingResponse{Listing: &listing}}
}

func (s *FakeWorkspace) MarketplaceConsumerListingList(req Request) Response {
	filter := consumerListingFilter(req.URL.Query())

	defer s.LockUnlock()()
	matches := slices.DeleteFunc(s.consumerListings(), func(listing marketplace.Listing) bool {
		return !filter(listing)
	})
	page, nextPageToken, errResponse := pageByOffset(req, matches, "page_size")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: marketplace.ListListingsResponse{Listings: page, NextPageToken: nextPageToken}}
}

// MarketplaceConsumerListingSearch finds the query in the names of the listings, in any
// case, in place of the API's fuzzy matching.
func (s *FakeWorkspace) MarketplaceConsumerListingSearch(req Request) Response {
	query := req.URL.Query()
	filter := consumerListingFilter(query)
	text := strings.ToLower(query.Get("query"))

	defer s.LockUnlock()()
	matches := slices.DeleteFunc(s.consumerListings(), func(listing marketplace.Listing) bool {
		return !filter(listing) || !strings.Contains(strings.ToLower(listing.Summary.Name), text)
	})
	page, nextPageToken, errResponse := pageByOffset(req, matches, "page_size")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: marketplace.SearchListingsResponse{Listings: page, NextPageToken: nextPageToken}}
}

// MarketplaceConsumerListingBatchGet returns the listings that the ids query parameters name
// and that reach a consumer, in their order, and leaves out an ID that names none. `consumer-listings
// batch-get` has no flag for ids yet, so only a raw request, such as `databricks api get`,
// sends them.
func (s *FakeWorkspace) MarketplaceConsumerListingBatchGet(req Request) Response {
	defer s.LockUnlock()()
	var response marketplace.BatchGetListingsResponse
	for _, id := range req.URL.Query()["ids"] {
		if listing, ok := s.findConsumerListing(id); ok {
			response.Listings = append(response.Listings, listing)
		}
	}
	return Response{Body: response}
}
