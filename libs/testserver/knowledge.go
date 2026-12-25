package testserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/databricks/databricks-sdk-go/service/knowledge"
)

type fakeKnowledgePage struct {
	page      knowledge.Page
	requestID string
	caller    string
	links     map[string]knowledge.AssetLink
}

func addKnowledgeHandlers(server *Server) {
	const pages = "/api/2.0/knowledge/pages"
	const page = pages + "/{page}"
	const links = page + "/asset-link-categories/{category}/asset-links"

	server.Handle("POST", pages, createKnowledgePage)
	server.Handle("GET", pages, listKnowledgePages)
	server.Handle("POST", links, withKnowledgePage(createAssetLink))
	for _, method := range []string{"GET", "DELETE"} {
		server.Handle(method, page, withKnowledgePage(knowledgePage))
		server.Handle(method, links+"/{link}", withKnowledgePage(knowledgeAssetLink))
	}
}

func withKnowledgePage(f func(*fakeKnowledgePage, Request) Response) HandlerFunc {
	return func(req Request) any {
		defer req.Workspace.LockUnlock()()

		page := req.Workspace.KnowledgePages[req.Vars["page"]]
		if page == nil {
			return namedResourceNotFound("pages/" + req.Vars["page"])
		}
		return f(page, req)
	}
}

func createKnowledgePage(req Request) any {
	var page knowledge.Page
	if err := json.Unmarshal(req.Body, &page); err != nil {
		return invalidParameter(err.Error())
	}
	if !validKnowledgeDomain(page.Domain) {
		return invalidParameter("domain must have the form domains/{domain_id}")
	}
	if page.DisplayName == "" || utf8.RuneCountInString(page.DisplayName) > 200 {
		return invalidParameter("display_name must be between 1 and 200 characters")
	}
	if page.State == "" {
		page.State = knowledge.StateDraft
	} else if page.State != knowledge.StateDraft && page.State != knowledge.StatePublished {
		return invalidParameter("state must be DRAFT or PUBLISHED")
	}
	caller := userForToken(req.Token)
	if len(page.OwnerIds) == 0 {
		page.OwnerIds = []string{caller.Id}
	} else if len(page.OwnerIds) > 1 {
		return invalidParameter("a page can have only one owner")
	}
	if len(page.Synonyms) > 50 {
		return invalidParameter("a page can have at most 50 synonyms")
	}
	for i, synonym := range page.Synonyms {
		synonym = strings.TrimSpace(synonym)
		if synonym == "" || utf8.RuneCountInString(synonym) > 200 {
			return invalidParameter("synonyms must be between 1 and 200 characters")
		}
		page.Synonyms[i] = synonym
	}
	// The Page contract returns a sorted set of trimmed synonyms.
	slices.Sort(page.Synonyms)
	page.Synonyms = slices.Compact(page.Synonyms)

	requestID := req.URL.Query().Get("request_id")
	if requestID != "" {
		id, err := uuid.Parse(requestID)
		// RFC 9562 puts the version in the high four bits of octet 6.
		if err != nil || id[6]>>4 != 4 {
			return invalidParameter("request_id must be a UUIDv4")
		}
		requestID = id.String()
	}

	defer req.Workspace.LockUnlock()()

	pages := req.Workspace.KnowledgePages
	// A retry returns the current page even when its create payload changed.
	if requestID != "" {
		for _, existing := range pages {
			if existing.requestID == requestID && existing.caller == caller.UserName {
				return Response{Body: existing.page}
			}
		}
	}
	if page.State == knowledge.StatePublished {
		for _, existing := range pages {
			p := existing.page
			if p.State == page.State && p.Domain == page.Domain &&
				p.DisplayName == page.DisplayName {
				return apiError(http.StatusConflict, "ALREADY_EXISTS",
					"A published page named "+page.DisplayName+" already exists in "+page.Domain)
			}
		}
	}

	id := req.Workspace.nextUUID()
	page.Name = "pages/" + id
	page.CreateTime = nowTime(req.Workspace)
	page.UpdateTime = page.CreateTime
	pages[id] = &fakeKnowledgePage{
		page:      page,
		requestID: requestID,
		caller:    caller.UserName,
		links:     map[string]knowledge.AssetLink{},
	}
	return Response{Body: page}
}

func validKnowledgeDomain(domain string) bool {
	id, ok := strings.CutPrefix(domain, "domains/")
	return ok && id != "" && !strings.Contains(id, "/")
}

func knowledgePage(p *fakeKnowledgePage, req Request) Response {
	if req.Method == http.MethodDelete {
		delete(req.Workspace.KnowledgePages, req.Vars["page"])
		return Response{}
	}
	return Response{Body: p.page}
}

// The fake has no domain hierarchy, so a domain filter matches only that domain.
func listKnowledgePages(req Request) any {
	query := req.URL.Query()
	size := 50
	if raw := query.Get("page_size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			return invalidParameter("page_size must be between 1 and 100")
		}
		size = n
	}
	filter := strings.TrimSpace(query.Get("filter"))
	fields := map[string]bool{"domain": true, "state": true}
	terms, err := parseEqualityFilter(filter, fields)
	if err != nil {
		return invalidParameter(err.Error())
	}
	if domain, ok := terms["domain"]; ok && !validKnowledgeDomain(domain) {
		return invalidParameter("domain must have the form domains/{domain_id}")
	}
	if state, ok := terms["state"]; ok && state != "DRAFT" && state != "PUBLISHED" {
		return invalidParameter("state must be DRAFT or PUBLISHED")
	}

	defer req.Workspace.LockUnlock()()

	var pages []knowledge.Page
	for _, entry := range listChildren(req.Workspace.KnowledgePages, "") {
		p := entry.page
		if terms["domain"] != "" && p.Domain != terms["domain"] {
			continue
		}
		if terms["state"] != "" && string(p.State) != terms["state"] {
			continue
		}
		// List returns only the page metadata.
		pages = append(pages, knowledge.Page{
			Name:        p.Name,
			DisplayName: p.DisplayName,
			Domain:      p.Domain,
			State:       p.State,
			UpdateTime:  p.UpdateTime,
		})
	}
	items, next, invalid := pageAtOffset(req, pages, size)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: knowledge.ListPagesResponse{Pages: items, NextPageToken: next}}
}

func createAssetLink(p *fakeKnowledgePage, req Request) Response {
	category := req.Vars["category"]
	if category != "SOURCE" && category != "RELATED_ASSETS" {
		return invalidParameter("category must be SOURCE or RELATED_ASSETS")
	}
	var link knowledge.AssetLink
	if err := json.Unmarshal(req.Body, &link); err != nil {
		return invalidParameter(err.Error())
	}
	if err := link.AssetType.Set(string(link.AssetType)); err != nil {
		return invalidParameter(err.Error())
	}
	if link.AssetId == "" || link.AssetScopeId == "" {
		return invalidParameter("asset_id and asset_scope_id are required")
	}
	prefix := p.page.Name + "/asset-link-categories/" + category + "/asset-links/"
	for _, existing := range p.links {
		if strings.HasPrefix(existing.Name, prefix) && existing.AssetType == link.AssetType &&
			existing.AssetScopeId == link.AssetScopeId && existing.AssetId == link.AssetId {
			return Response{Body: existing}
		}
	}
	link.Name = prefix + req.Workspace.nextUUID()
	link.CreateTime = nowTime(req.Workspace)
	p.links[link.Name] = link
	return Response{Body: link}
}

func knowledgeAssetLink(p *fakeKnowledgePage, req Request) Response {
	name := strings.TrimPrefix(req.URL.Path, "/api/2.0/knowledge/")
	return getOrDeleteChild(req, p.links, name)
}
