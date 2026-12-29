package testserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/domains"
)

func createDomain(req Request) any {
	var domain domains.Domain
	if err := json.Unmarshal(req.Body, &domain); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if strings.TrimSpace(domain.TagKey) == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"tag_key is required.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	if parent := domain.ParentDomainId; parent != "" {
		if _, ok := s.Domains[parent]; !ok {
			return domainNotFound(parent)
		}
	}
	id := req.URL.Query().Get("domain_id")
	if id == "" {
		id = req.Workspace.nextUUID()
	}
	if _, ok := s.Domains[id]; ok {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
			"Domain "+id+" already exists.")
	}
	domain.DomainId = id
	domain.Name = "domains/" + id
	domain.CreateTime = nowTime(req.Workspace)
	domain.UpdateTime = domain.CreateTime
	// Draft is input-only. Preserve an explicit false on the resolved field.
	domain.EffectiveDraft = domain.Draft
	domain.Draft = false
	if i := slices.Index(domain.ForceSendFields, "Draft"); i >= 0 {
		domain.ForceSendFields[i] = "EffectiveDraft"
	}
	s.Domains[id] = domain
	return domain
}

func domainNotFound(id string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		"Domain "+id+" does not exist.")
}

func domainByID(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	domain, ok := s.Domains[id]
	if !ok {
		return domainNotFound(id)
	}
	if req.Method == http.MethodDelete {
		delete(s.Domains, id)
		return Response{}
	}
	return domain
}

func listDomains(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	query := req.URL.Query()
	if query.Has("page_size") {
		size, err := strconv.Atoi(query.Get("page_size"))
		if err != nil || size < 1 || size > 1000 {
			return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
				"page_size must be between 1 and 1000.")
		}
	}
	items := listChildren(s.Domains, "")
	if query.Has("parent_domain_id") {
		parent := query.Get("parent_domain_id")
		items = slices.DeleteFunc(items, func(d domains.Domain) bool {
			return d.ParentDomainId != parent
		})
	}
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return domains.ListDomainsResponse{Domains: page, NextPageToken: token}
}
