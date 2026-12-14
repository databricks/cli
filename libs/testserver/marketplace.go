package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/marketplace"
)

// The Marketplace provider and exchange APIs. The fake has no listings, so a listing ID
// that a request names is not checked, and the listing's name stays empty.

// marketplaceAnalyticsDashboardTemplateVersion is the version of the template that a new
// provider analytics dashboard is created from, which is also the latest version.
const marketplaceAnalyticsDashboardTemplateVersion = 5

// maxExchangesPerListing is the number of exchanges that one listing can be linked to.
const maxExchangesPerListing = 10

func marketplaceError(statusCode int, errorCode, message string) Response {
	return Response{
		StatusCode: statusCode,
		Body:       map[string]string{"error_code": errorCode, "message": message},
	}
}

func marketplaceNotFound(message string) Response {
	return marketplaceError(http.StatusNotFound, "NOT_FOUND", message)
}

func marketplaceInvalid(message string) Response {
	return marketplaceError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", message)
}

// parseMarketplaceRequest decodes a request body into out, or returns the 400 of a body
// that doesn't decode.
func parseMarketplaceRequest(req Request, out any) *Response {
	if err := json.Unmarshal(req.Body, out); err != nil {
		return &Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}
	return nil
}

// marketplacePage returns the page that the request selects of the items that keep holds,
// in the order of their IDs, which is the order in which they were created, and the next
// page's token.
func marketplacePage[T any](req Request, items map[string]T, keep func(T) bool) ([]T, string, *Response) {
	var values []T
	for _, id := range slices.Sorted(maps.Keys(items)) {
		if keep(items[id]) {
			values = append(values, items[id])
		}
	}
	return pageByOffset(req, values, "page_size")
}

func keepAll[T any](T) bool { return true }

// providerServerField returns the 400 of a provider profile in the request body that sets
// a field that only the server sets, even to its zero value.
func providerServerField(req Request) *Response {
	var request struct {
		Provider map[string]json.RawMessage `json:"provider"`
	}
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return errResponse
	}
	for _, field := range []struct{ key, name string }{{"id", "id"}, {"is_featured", "is featured"}} {
		if _, ok := request.Provider[field.key]; ok {
			errResponse := marketplaceInvalid(field.name + " is not allowed in the request")
			return &errResponse
		}
	}
	return nil
}

func (s *FakeWorkspace) marketplaceProviderNameTaken(name, exceptID string) bool {
	for id, provider := range s.MarketplaceProviders {
		if provider.Name == name && id != exceptID {
			return true
		}
	}
	return false
}

func (s *FakeWorkspace) MarketplaceProviderCreate(req Request) Response {
	var request marketplace.CreateProviderRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}
	if errResponse := providerServerField(req); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	provider := request.Provider
	if s.marketplaceProviderNameTaken(provider.Name, "") {
		return marketplaceError(http.StatusConflict, "ALREADY_EXISTS", "A record with the same provider name + account id + cloud combination already exists.")
	}
	provider.Id = nextUUID()
	// Create ignores the icons, which only an update sets, and the server fills their paths.
	provider.IconFileId = ""
	provider.DarkModeIconFileId = ""
	provider.IconFilePath = ""
	provider.DarkModeIconFilePath = ""
	s.MarketplaceProviders[provider.Id] = provider
	return Response{Body: marketplace.CreateProviderResponse{Id: provider.Id}}
}

func (s *FakeWorkspace) MarketplaceProviderGet(id string) Response {
	defer s.LockUnlock()()

	provider, ok := s.MarketplaceProviders[id]
	if !ok {
		return marketplaceNotFound(fmt.Sprintf("Provider id %s is not found", id))
	}
	return Response{Body: marketplace.GetProviderResponse{Provider: &provider}}
}

func (s *FakeWorkspace) MarketplaceProviderList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, errResponse := marketplacePage(req, s.MarketplaceProviders, keepAll)
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: marketplace.ListProvidersResponse{Providers: page, NextPageToken: nextPageToken}}
}

// MarketplaceProviderUpdate replaces the stored profile with the request's, which holds
// the fields that don't change too.
func (s *FakeWorkspace) MarketplaceProviderUpdate(req Request, id string) Response {
	var request marketplace.UpdateProviderRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}
	if errResponse := providerServerField(req); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	stored, ok := s.MarketplaceProviders[id]
	if !ok {
		return marketplaceNotFound(fmt.Sprintf("Provider id %s is not found", id))
	}
	provider := request.Provider
	if s.marketplaceProviderNameTaken(provider.Name, id) {
		return marketplaceError(http.StatusConflict, "ALREADY_EXISTS", "A record with the same provider name + account id + cloud combination already exists.")
	}
	for _, iconID := range []string{provider.IconFileId, provider.DarkModeIconFileId} {
		if _, ok := s.MarketplaceFiles[iconID]; iconID != "" && !ok {
			return marketplaceNotFound(fmt.Sprintf("Icon file %s is not found.", iconID))
		}
	}
	provider.Id = id
	provider.IsFeatured = stored.IsFeatured
	provider.IconFilePath = marketplaceFileDownloadLink(provider.IconFileId)
	provider.DarkModeIconFilePath = marketplaceFileDownloadLink(provider.DarkModeIconFileId)
	s.MarketplaceProviders[id] = provider
	return Response{Body: marketplace.UpdateProviderResponse{Provider: &provider}}
}

func (s *FakeWorkspace) MarketplaceProviderDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.MarketplaceProviders[id]; !ok {
		return marketplaceNotFound(fmt.Sprintf("Provider id %s is not found", id))
	}
	delete(s.MarketplaceProviders, id)
	return Response{}
}

// marketplaceFileDownloadLink returns the URL of the content of the file with the ID, or
// an empty string for no file.
func marketplaceFileDownloadLink(id string) string {
	if id == "" {
		return ""
	}
	return "https://marketplace-files.test/download/" + id
}

// marketplaceFileTypes holds the parent type and the media types that the API allows for
// each type of file it creates.
var marketplaceFileTypes = map[marketplace.MarketplaceFileType]struct {
	parent     marketplace.FileParentType
	mediaTypes []string
}{
	marketplace.MarketplaceFileTypeProviderIcon:     {marketplace.FileParentTypeProvider, []string{"image/jpeg", "image/png", "image/svg+xml"}},
	marketplace.MarketplaceFileTypeEmbeddedNotebook: {marketplace.FileParentTypeListing, []string{"text/html"}},
	"EMBEDDED_MARKDOWN":                             {marketplace.FileParentTypeListing, []string{"text/markdown"}},
	"COMMIT_DRAWDOWN_REQUEST_ATTACHMENT":            {marketplace.FileParentTypeListing, []string{"application/pdf"}},
	"SCREENSHOT":                                    {marketplace.FileParentTypeListing, []string{"image/jpeg", "image/png"}},
	"AGENT_KIT_MANIFEST":                            {marketplace.FileParentTypeListing, []string{"application/json"}},
}

func (s *FakeWorkspace) MarketplaceFileCreate(req Request) Response {
	var request marketplace.CreateFileRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	parent := request.FileParent
	fileType, ok := marketplaceFileTypes[request.MarketplaceFileType]
	if !ok || fileType.parent != parent.FileParentType {
		return marketplaceInvalid(fmt.Sprintf("%s is not allowed with %s in the request", parent.FileParentType, request.MarketplaceFileType))
	}
	mediaType, _, err := mime.ParseMediaType(request.MimeType)
	if err != nil {
		return marketplaceInvalid("Could not parse mime type " + request.MimeType)
	}
	if !slices.Contains(fileType.mediaTypes, mediaType) {
		return marketplaceInvalid(fmt.Sprintf("Mime type %s is not supported for %s.", request.MimeType, request.MarketplaceFileType))
	}

	defer s.LockUnlock()()

	if _, ok := s.MarketplaceProviders[parent.ParentId]; parent.FileParentType == marketplace.FileParentTypeProvider && !ok {
		return marketplaceError(http.StatusInternalServerError, "INTERNAL_ERROR", fmt.Sprintf("File parent provider id %s is not found.", parent.ParentId))
	}
	now := req.nowMilli()
	file := marketplace.FileInfo{
		Id:                  nextUUID(),
		DisplayName:         request.DisplayName,
		FileParent:          &parent,
		MarketplaceFileType: request.MarketplaceFileType,
		MimeType:            request.MimeType,
		// A new file waits for its content, which the caller uploads to the URL below.
		Status:    marketplace.FileStatusFileStatusStaging,
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.MarketplaceFiles[file.Id] = file
	return Response{Body: marketplace.CreateFileResponse{
		FileInfo:  &file,
		UploadUrl: "https://marketplace-files.test/upload/" + file.Id,
	}}
}

func (s *FakeWorkspace) MarketplaceFileGet(id string) Response {
	defer s.LockUnlock()()

	file, ok := s.MarketplaceFiles[id]
	if !ok {
		return marketplaceNotFound(fmt.Sprintf("File id %s was not found", id))
	}
	// Only a get links the file's content.
	file.DownloadLink = marketplaceFileDownloadLink(id)
	return Response{Body: marketplace.GetFileResponse{FileInfo: &file}}
}

// MarketplaceFileList lists the files of the parent that the query names as
// file_parent.file_parent_type and file_parent.parent_id.
func (s *FakeWorkspace) MarketplaceFileList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	if !query.Has("file_parent.file_parent_type") || !query.Has("file_parent.parent_id") {
		return marketplaceInvalid("file_parent is required")
	}
	parent := marketplace.FileParent{
		FileParentType: marketplace.FileParentType(query.Get("file_parent.file_parent_type")),
		ParentId:       query.Get("file_parent.parent_id"),
	}
	page, nextPageToken, errResponse := marketplacePage(req, s.MarketplaceFiles, func(file marketplace.FileInfo) bool {
		return file.FileParent.FileParentType == parent.FileParentType && file.FileParent.ParentId == parent.ParentId
	})
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: marketplace.ListFilesResponse{FileInfos: page, NextPageToken: nextPageToken}}
}

// MarketplaceFileDelete refuses to delete a provider's icon.
func (s *FakeWorkspace) MarketplaceFileDelete(id string) Response {
	defer s.LockUnlock()()

	inUse := false
	for _, provider := range s.MarketplaceProviders {
		inUse = inUse || provider.IconFileId == id || provider.DarkModeIconFileId == id
	}
	if _, ok := s.MarketplaceFiles[id]; !ok || inUse {
		return marketplaceNotFound(fmt.Sprintf("File id %s is not found or is still in use and could not be deleted", id))
	}
	delete(s.MarketplaceFiles, id)
	return Response{}
}

func (s *FakeWorkspace) marketplaceExchangeNameTaken(name, exceptID string) bool {
	for id, exchange := range s.MarketplaceExchanges {
		if exchange.Name == name && id != exceptID {
			return true
		}
	}
	return false
}

func (s *FakeWorkspace) MarketplaceExchangeCreate(req Request) Response {
	var request marketplace.CreateExchangeRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	if s.marketplaceExchangeNameTaken(request.Exchange.Name, "") {
		return marketplaceError(http.StatusConflict, "ALREADY_EXISTS", "A record with the same exchange name under the same account and metastore already exists.")
	}
	now := req.nowMilli()
	exchange := marketplace.Exchange{
		Id:        nextUUID(),
		Name:      request.Exchange.Name,
		Comment:   request.Exchange.Comment,
		CreatedAt: now,
		CreatedBy: userForToken(req.Token).UserName,
		UpdatedAt: now,
		UpdatedBy: userForToken(req.Token).UserName,
	}
	s.MarketplaceExchanges[exchange.Id] = exchange
	return Response{Body: marketplace.CreateExchangeResponse{ExchangeId: exchange.Id}}
}

// exchangeWithLinks returns the exchange with its filters and the listings it links,
// which the fake stores apart from it.
func (s *FakeWorkspace) exchangeWithLinks(exchange marketplace.Exchange) marketplace.Exchange {
	for _, id := range slices.Sorted(maps.Keys(s.MarketplaceExchangeFilters)) {
		if filter := s.MarketplaceExchangeFilters[id]; filter.ExchangeId == exchange.Id {
			exchange.Filters = append(exchange.Filters, filter)
		}
	}
	exchange.LinkedListings = s.exchangeListings(exchange.Id)
	return exchange
}

func (s *FakeWorkspace) exchangeListings(exchangeID string) []marketplace.ExchangeListing {
	var links []marketplace.ExchangeListing
	for _, id := range slices.Sorted(maps.Keys(s.MarketplaceExchangeListings)) {
		if link := s.MarketplaceExchangeListings[id]; link.ExchangeId == exchangeID {
			links = append(links, s.withExchangeName(link))
		}
	}
	return links
}

// withExchangeName returns the link with the current name of its exchange, which the API
// joins in when it reads a link, so that a rename shows.
func (s *FakeWorkspace) withExchangeName(link marketplace.ExchangeListing) marketplace.ExchangeListing {
	link.ExchangeName = s.MarketplaceExchanges[link.ExchangeId].Name
	return link
}

func (s *FakeWorkspace) MarketplaceExchangeGet(id string) Response {
	defer s.LockUnlock()()

	exchange, ok := s.MarketplaceExchanges[id]
	if !ok {
		return marketplaceNotFound(fmt.Sprintf("Exchange id %s is not found", id))
	}
	exchange = s.exchangeWithLinks(exchange)
	return Response{Body: marketplace.GetExchangeResponse{Exchange: &exchange}}
}

func (s *FakeWorkspace) MarketplaceExchangeList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, errResponse := marketplacePage(req, s.MarketplaceExchanges, keepAll)
	if errResponse != nil {
		return *errResponse
	}
	for i := range page {
		page[i] = s.exchangeWithLinks(page[i])
	}
	return Response{Body: marketplace.ListExchangesResponse{Exchanges: page, NextPageToken: nextPageToken}}
}

// MarketplaceExchangeUpdate sets the exchange's name and comment, so a comment that the
// request leaves out is cleared.
func (s *FakeWorkspace) MarketplaceExchangeUpdate(req Request, id string) Response {
	var request marketplace.UpdateExchangeRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	exchange, ok := s.MarketplaceExchanges[id]
	if !ok {
		return marketplaceNotFound(fmt.Sprintf("Exchange id %s is not found", id))
	}
	if s.marketplaceExchangeNameTaken(request.Exchange.Name, id) {
		return marketplaceError(http.StatusConflict, "ALREADY_EXISTS", "A record with the same exchange name under the same account and metastore already exists.")
	}
	exchange.Name = request.Exchange.Name
	exchange.Comment = request.Exchange.Comment
	exchange.UpdatedAt = req.nowMilli()
	exchange.UpdatedBy = userForToken(req.Token).UserName
	s.MarketplaceExchanges[id] = exchange
	exchange = s.exchangeWithLinks(exchange)
	return Response{Body: marketplace.UpdateExchangeResponse{Exchange: &exchange}}
}

// MarketplaceExchangeDelete deletes the exchange with its filters, and refuses while a
// listing is linked to it.
func (s *FakeWorkspace) MarketplaceExchangeDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.MarketplaceExchanges[id]; !ok {
		return marketplaceNotFound(fmt.Sprintf("Exchange id %s is not found", id))
	}
	if links := s.exchangeListings(id); len(links) > 0 {
		return marketplaceInvalid(fmt.Sprintf("Found %d listings still linked to this exchange. Cannot delete the exchange with linked listings.", len(links)))
	}
	maps.DeleteFunc(s.MarketplaceExchangeFilters, func(_ string, filter marketplace.ExchangeFilter) bool {
		return filter.ExchangeId == id
	})
	delete(s.MarketplaceExchanges, id)
	return Response{}
}

func (s *FakeWorkspace) MarketplaceExchangeFilterCreate(req Request) Response {
	var request marketplace.CreateExchangeFilterRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	filter := request.Filter
	if _, ok := s.MarketplaceExchanges[filter.ExchangeId]; !ok {
		return marketplaceError(http.StatusInternalServerError, "INTERNAL_ERROR", fmt.Sprintf("No exchange record(s) found for id %s with the given account and metastore information.", filter.ExchangeId))
	}
	now := req.nowMilli()
	filter.Id = nextUUID()
	filter.CreatedAt = now
	filter.CreatedBy = userForToken(req.Token).UserName
	filter.UpdatedAt = now
	filter.UpdatedBy = userForToken(req.Token).UserName
	s.MarketplaceExchangeFilters[filter.Id] = filter
	return Response{Body: marketplace.CreateExchangeFilterResponse{FilterId: filter.Id}}
}

func (s *FakeWorkspace) MarketplaceExchangeFilterList(req Request) Response {
	defer s.LockUnlock()()

	exchangeID := req.URL.Query().Get("exchange_id")
	page, nextPageToken, errResponse := marketplacePage(req, s.MarketplaceExchangeFilters, func(filter marketplace.ExchangeFilter) bool {
		return filter.ExchangeId == exchangeID
	})
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: marketplace.ListExchangeFiltersResponse{Filters: page, NextPageToken: nextPageToken}}
}

// MarketplaceExchangeFilterUpdate sets the filter's name, type and value; its exchange
// doesn't change.
func (s *FakeWorkspace) MarketplaceExchangeFilterUpdate(req Request, id string) Response {
	var request marketplace.UpdateExchangeFilterRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	filter, ok := s.MarketplaceExchangeFilters[id]
	if !ok {
		return marketplaceNotFound(fmt.Sprintf("Exchange filter id %s is not found", id))
	}
	filter.Name = request.Filter.Name
	filter.FilterType = request.Filter.FilterType
	filter.FilterValue = request.Filter.FilterValue
	filter.UpdatedAt = req.nowMilli()
	filter.UpdatedBy = userForToken(req.Token).UserName
	s.MarketplaceExchangeFilters[id] = filter
	return Response{Body: marketplace.UpdateExchangeFilterResponse{Filter: &filter}}
}

func (s *FakeWorkspace) MarketplaceExchangeFilterDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.MarketplaceExchangeFilters[id]; !ok {
		return marketplaceNotFound(fmt.Sprintf("Exchange filter id %s is not found", id))
	}
	delete(s.MarketplaceExchangeFilters, id)
	return Response{}
}

func (s *FakeWorkspace) MarketplaceExchangeListingAdd(req Request) Response {
	var request marketplace.AddExchangeForListingRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	linked := 0
	for _, link := range s.MarketplaceExchangeListings {
		if link.ListingId != request.ListingId {
			continue
		}
		if link.ExchangeId == request.ExchangeId {
			return marketplaceError(http.StatusConflict, "ALREADY_EXISTS", "A record with the same exchange id and listing id already exists.")
		}
		linked++
	}
	if linked >= maxExchangesPerListing {
		return marketplaceInvalid(fmt.Sprintf("A listing can only have %d exchanges linked at max.", maxExchangesPerListing))
	}
	if _, ok := s.MarketplaceExchanges[request.ExchangeId]; !ok {
		return marketplaceError(http.StatusInternalServerError, "INTERNAL_ERROR", fmt.Sprintf("No exchange record(s) found for id %s or listing for id %s with the given account and metastore information.", request.ExchangeId, request.ListingId))
	}
	link := marketplace.ExchangeListing{
		Id:         nextUUID(),
		ExchangeId: request.ExchangeId,
		ListingId:  request.ListingId,
		CreatedAt:  req.nowMilli(),
		CreatedBy:  userForToken(req.Token).UserName,
	}
	s.MarketplaceExchangeListings[link.Id] = link
	link = s.withExchangeName(link)
	return Response{Body: marketplace.AddExchangeForListingResponse{ExchangeForListing: &link}}
}

func (s *FakeWorkspace) MarketplaceExchangeListingDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.MarketplaceExchangeListings[id]; !ok {
		return marketplaceNotFound(fmt.Sprintf("Exchange listing id %s is not found", id))
	}
	delete(s.MarketplaceExchangeListings, id)
	return Response{}
}

// MarketplaceExchangesForListing lists the links of the listing that the query names.
func (s *FakeWorkspace) MarketplaceExchangesForListing(req Request) Response {
	defer s.LockUnlock()()

	listingID := req.URL.Query().Get("listing_id")
	page, nextPageToken, errResponse := marketplacePage(req, s.MarketplaceExchangeListings, func(link marketplace.ExchangeListing) bool {
		return link.ListingId == listingID
	})
	if errResponse != nil {
		return *errResponse
	}
	for i := range page {
		page[i] = s.withExchangeName(page[i])
	}
	return Response{Body: marketplace.ListExchangesForListingResponse{ExchangeListing: page, NextPageToken: nextPageToken}}
}

// MarketplaceListingsForExchange lists the links of the exchange that the query names.
func (s *FakeWorkspace) MarketplaceListingsForExchange(req Request) Response {
	defer s.LockUnlock()()

	exchangeID := req.URL.Query().Get("exchange_id")
	page, nextPageToken, errResponse := marketplacePage(req, s.MarketplaceExchangeListings, func(link marketplace.ExchangeListing) bool {
		return link.ExchangeId == exchangeID
	})
	if errResponse != nil {
		return *errResponse
	}
	for i := range page {
		page[i] = s.withExchangeName(page[i])
	}
	return Response{Body: marketplace.ListListingsForExchangeResponse{ExchangeListings: page, NextPageToken: nextPageToken}}
}

// The API's error messages for the dashboard also name the account, the user and the
// workspace, which the fake leaves out.

func (s *FakeWorkspace) MarketplaceAnalyticsDashboardCreate() Response {
	defer s.LockUnlock()()

	if s.MarketplaceAnalyticsDashboard != nil {
		return marketplaceInvalid("Provider analytics dashboard already exists")
	}
	s.MarketplaceAnalyticsDashboard = &marketplace.ListProviderAnalyticsDashboardResponse{
		Id:          nextUUID(),
		DashboardId: nextDashboardID(),
		Version:     marketplaceAnalyticsDashboardTemplateVersion,
	}
	return Response{Body: marketplace.ProviderAnalyticsDashboard{Id: s.MarketplaceAnalyticsDashboard.Id}}
}

// MarketplaceAnalyticsDashboardGet returns an empty body before the dashboard is created.
func (s *FakeWorkspace) MarketplaceAnalyticsDashboardGet() Response {
	defer s.LockUnlock()()

	if s.MarketplaceAnalyticsDashboard == nil {
		return Response{Body: map[string]any{}}
	}
	return Response{Body: *s.MarketplaceAnalyticsDashboard}
}

// MarketplaceAnalyticsDashboardUpdate updates the dashboard to the template version that
// the request names. A dashboard on the latest version is already up to date, and an
// older one can't be downgraded, but the API accepts its own version, which reimports the
// template, though the command's help asks for a newer one.
func (s *FakeWorkspace) MarketplaceAnalyticsDashboardUpdate(req Request, id string) Response {
	var request marketplace.UpdateProviderAnalyticsDashboardRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	dashboard := s.MarketplaceAnalyticsDashboard
	switch {
	case dashboard == nil:
		return marketplaceInvalid("Provider analytics dashboard does not exists")
	case dashboard.Id != id:
		return marketplaceInvalid("Provider analytics dashboard invalid id was supplied")
	case dashboard.Version == marketplaceAnalyticsDashboardTemplateVersion:
		return marketplaceInvalid("Provider analytics dashboard is already up to date")
	case dashboard.Version > request.Version:
		return marketplaceInvalid("Provider analytics downgrade version is not allowed")
	}
	dashboard.Version = request.Version
	return Response{Body: marketplace.UpdateProviderAnalyticsDashboardResponse{
		Id:          dashboard.Id,
		DashboardId: dashboard.DashboardId,
		Version:     dashboard.Version,
	}}
}

// MarketplacePersonalizationRequestCreate is a consumer's request for a listing, which the
// listing's provider then lists and answers. A consumer has at most one request for each
// listing.
func (s *FakeWorkspace) MarketplacePersonalizationRequestCreate(req Request, listingID string) Response {
	var request marketplace.CreatePersonalizationRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	consumer := userForToken(req.Token)
	for _, existing := range s.MarketplacePersonalizationRequests {
		// The contact's email is always the consumer's, since the request can't set it.
		if existing.ListingId != listingID || existing.ContactInfo.Email != consumer.UserName {
			continue
		}
		message := fmt.Sprintf("User %s has an outstanding request with status %s for listing %s", consumer.Id, existing.Status, listingID)
		if existing.Status == marketplace.PersonalizationRequestStatusFulfilled {
			message = fmt.Sprintf("User %s request for listing %s has already been fulfilled", consumer.Id, listingID)
		}
		return marketplaceError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS", message)
	}
	now := req.nowMilli()
	personalizationRequest := marketplace.PersonalizationRequest{
		Id:          nextUUID(),
		ListingId:   listingID,
		Comment:     request.Comment,
		IntendedUse: request.IntendedUse,
		ContactInfo: &marketplace.ContactInfo{
			FirstName: request.FirstName,
			LastName:  request.LastName,
			Company:   request.Company,
			Email:     consumer.UserName,
		},
		RecipientType:    request.RecipientType,
		IsFromLighthouse: request.IsFromLighthouse,
		// The consumer's Unity Catalog metastore, which receives the share.
		MetastoreId:    TestMetastore.MetastoreId,
		ConsumerRegion: marketplace.RegionInfo{Cloud: "aws", Region: "us-west-2"},
		Status:         marketplace.PersonalizationRequestStatusNew,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	s.MarketplacePersonalizationRequests[personalizationRequest.Id] = personalizationRequest
	return Response{Body: marketplace.CreatePersonalizationRequestResponse{Id: personalizationRequest.Id}}
}

func (s *FakeWorkspace) MarketplacePersonalizationRequestList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, errResponse := marketplacePage(req, s.MarketplacePersonalizationRequests, keepAll)
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: marketplace.ListAllPersonalizationRequestsResponse{PersonalizationRequests: page, NextPageToken: nextPageToken}}
}

// personalizationRequestTransitions holds the statuses that a request of each status can
// move to. The API also lets a request keep its status, other than a fulfilled or denied
// one, which the command's help leaves out.
var personalizationRequestTransitions = map[marketplace.PersonalizationRequestStatus][]marketplace.PersonalizationRequestStatus{
	marketplace.PersonalizationRequestStatusNew:            {marketplace.PersonalizationRequestStatusNew, marketplace.PersonalizationRequestStatusRequestPending, marketplace.PersonalizationRequestStatusFulfilled, marketplace.PersonalizationRequestStatusDenied},
	marketplace.PersonalizationRequestStatusRequestPending: {marketplace.PersonalizationRequestStatusRequestPending, marketplace.PersonalizationRequestStatusFulfilled, marketplace.PersonalizationRequestStatusDenied},
	marketplace.PersonalizationRequestStatusFulfilled:      {marketplace.PersonalizationRequestStatusDenied},
	marketplace.PersonalizationRequestStatusDenied:         {marketplace.PersonalizationRequestStatusRequestPending},
}

// MarketplacePersonalizationRequestUpdate moves the request to a new status, with the
// share that a fulfilled request grants.
func (s *FakeWorkspace) MarketplacePersonalizationRequestUpdate(req Request, listingID, requestID string) Response {
	var request marketplace.UpdatePersonalizationRequestRequest
	if errResponse := parseMarketplaceRequest(req, &request); errResponse != nil {
		return *errResponse
	}

	defer s.LockUnlock()()

	personalizationRequest, ok := s.MarketplacePersonalizationRequests[requestID]
	if !ok {
		return marketplaceNotFound("Could not find personalization request with id " + requestID)
	}
	if personalizationRequest.ListingId != listingID {
		return marketplaceNotFound("Could not find personalization request: " + requestID)
	}
	if !slices.Contains(personalizationRequestTransitions[personalizationRequest.Status], request.Status) {
		return marketplaceInvalid(fmt.Sprintf("Cannot perform state transition %s => %s", personalizationRequest.Status, request.Status))
	}
	if request.Share != nil && request.Status != marketplace.PersonalizationRequestStatusFulfilled {
		return marketplaceInvalid(fmt.Sprintf("Share id: %s is only permitted if fulfilling", request.Share.Name))
	}
	personalizationRequest.Status = request.Status
	personalizationRequest.StatusMessage = request.Reason
	if request.Share != nil {
		personalizationRequest.Share = request.Share
	}
	personalizationRequest.UpdatedAt = req.nowMilli()
	s.MarketplacePersonalizationRequests[requestID] = personalizationRequest
	return Response{Body: marketplace.UpdatePersonalizationRequestResponse{Request: &personalizationRequest}}
}
