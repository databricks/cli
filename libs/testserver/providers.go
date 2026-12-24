package testserver

import (
	"cmp"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/sharing"
)

type deltaProvider struct {
	info  sharing.ProviderInfo
	token string
}

// A profile from recipient activation uses the Delta Sharing protocol's
// camelCase keys. The provider API never returns the bearer token.
func (p *deltaProvider) setProfile(raw string) *Response {
	var profile sharing.RetrieveTokenResponse
	if json.Unmarshal([]byte(raw), &profile) != nil || profile.Endpoint == "" {
		resp := apiError(400, "INVALID_PARAMETER_VALUE",
			"A recipient profile with an endpoint is required.")
		return &resp
	}
	p.token = profile.BearerToken
	p.info.RecipientProfile = &sharing.RecipientProfile{
		Endpoint:                profile.Endpoint,
		ShareCredentialsVersion: profile.ShareCredentialsVersion,
	}
	return nil
}

func providerNotFound(name string) Response {
	return ucDoesNotExist("RESOURCE_DOES_NOT_EXIST", "Provider", name)
}

func (s *FakeWorkspace) providerCreate(req Request) Response {
	var create sharing.CreateProvider
	if err := json.Unmarshal(req.Body, &create); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	defer s.LockUnlock()()
	if _, ok := s.providers[create.Name]; ok {
		return sharingConflict("Provider", create.Name)
	}
	now := req.nowMilli()
	user := s.CurrentUser().UserName
	p := deltaProvider{info: sharing.ProviderInfo{
		Name:               create.Name,
		AuthenticationType: create.AuthenticationType,
		Comment:            create.Comment,
		Owner:              user,
		CreatedAt:          now,
		CreatedBy:          user,
		UpdatedAt:          now,
		UpdatedBy:          user,
	}}
	if create.AuthenticationType == sharing.AuthenticationTypeDatabricks {
		// The same fake metastore plays both sides of Databricks-to-Databricks sharing.
		p.info.Cloud = "aws"
		p.info.MetastoreId = TestMetastore.MetastoreId
		p.info.Region = s.Metastores[p.info.MetastoreId].Region
		p.info.DataProviderGlobalMetastoreId = p.info.Cloud + ":" +
			p.info.Region + ":" + p.info.MetastoreId
	} else if err := p.setProfile(create.RecipientProfileStr); err != nil {
		return *err
	}
	s.providers[create.Name] = p
	return Response{Body: p.info}
}

func (s *FakeWorkspace) providerGet(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	p, ok := s.providers[name]
	if !ok {
		return providerNotFound(name)
	}
	return Response{Body: p.info}
}

func (s *FakeWorkspace) providerList(req Request) Response {
	defer s.LockUnlock()()

	id := req.URL.Query().Get("data_provider_global_metastore_id")
	var items []sharing.ProviderInfo
	for _, p := range listChildren(s.providers, "") {
		if id == "" || p.info.DataProviderGlobalMetastoreId == id {
			items = append(items, p.info)
		}
	}
	page, next, err := pageUCItems(req, items)
	if err != nil {
		return *err
	}
	return Response{Body: sharing.ListProvidersResponse{
		Providers: page, NextPageToken: next,
	}}
}

func (s *FakeWorkspace) providerDelete(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	if _, ok := s.providers[name]; !ok {
		return providerNotFound(name)
	}
	delete(s.providers, name)
	return Response{}
}

func (s *FakeWorkspace) providerUpdate(req Request) Response {
	var update sharing.UpdateProvider
	if err := json.Unmarshal(req.Body, &update); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	fields, err := parseUCUpdate(req.Body, "UpdateProvider")
	if err != nil {
		return *err
	}

	defer s.LockUnlock()()
	name := req.Vars["name"]
	p, ok := s.providers[name]
	if !ok {
		return providerNotFound(name)
	}
	if update.NewName != "" && update.NewName != name {
		if _, exists := s.providers[update.NewName]; exists {
			return sharingConflict("Provider", update.NewName)
		}
		p.info.Name = update.NewName
	}
	if _, ok := fields["recipient_profile_str"]; ok {
		if err := p.setProfile(update.RecipientProfileStr); err != nil {
			return *err
		}
		delete(fields, "recipient_profile_str")
	}
	applyUpdatedFields(&p.info, update, fields)
	p.info.UpdatedAt = req.nowMilli()
	p.info.UpdatedBy = s.CurrentUser().UserName
	delete(s.providers, name)
	s.providers[p.info.Name] = p
	return Response{Body: p.info}
}

func (s *FakeWorkspace) providerCanRead(
	p deltaProvider, share *deltaShare, now int64,
) bool {
	for _, r := range s.Recipients {
		if !share.grants[r.Id] {
			continue
		}
		if p.info.AuthenticationType == sharing.AuthenticationTypeDatabricks {
			if r.DataRecipientGlobalMetastoreId == p.info.DataProviderGlobalMetastoreId {
				return true
			}
			continue
		}
		for _, token := range r.Tokens {
			if recipientTokenActive(token, now) && p.token == "bearer-"+token.Id {
				return true
			}
		}
	}
	return false
}

func (s *FakeWorkspace) providerListShares(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	p, ok := s.providers[name]
	if !ok {
		return providerNotFound(name)
	}
	var items []sharing.ProviderShare
	now := req.nowMilli()
	for _, share := range listChildren(s.shares, "") {
		if s.providerCanRead(p, share, now) {
			items = append(items, sharing.ProviderShare{Name: share.info.Name})
		}
	}
	page, next, err := pageUCItems(req, items)
	if err != nil {
		return *err
	}
	return Response{Body: sharing.ListProviderSharesResponse{
		Shares: page, NextPageToken: next,
	}}
}

func (s *FakeWorkspace) providerShare(req Request) (*deltaShare, *Response) {
	provider := req.Vars["provider"]
	p, ok := s.providers[provider]
	if !ok {
		resp := providerNotFound(provider)
		return nil, &resp
	}
	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok || !s.providerCanRead(p, share, req.nowMilli()) {
		resp := shareNotFound(name)
		return nil, &resp
	}
	return share, nil
}

func limitAssets[T any](assets []T, limit string) []T {
	if n, _ := strconv.Atoi(limit); n > 0 && n < len(assets) {
		return assets[:n]
	}
	return assets
}

func (s *FakeWorkspace) providerShareAssets(req Request) Response {
	defer s.LockUnlock()()

	share, err := s.providerShare(req)
	if err != nil {
		return *err
	}
	name := share.info.Name
	result := sharing.ListProviderShareAssetsResponse{
		Share: &sharing.Share{Name: name},
	}
	for _, obj := range share.info.Objects {
		alias := cmp.Or(obj.SharedAs, obj.StringSharedAs)
		schema, asset, _ := strings.Cut(alias, ".")
		switch obj.DataObjectType {
		case sharing.SharedDataObjectDataObjectTypeTable,
			sharing.SharedDataObjectDataObjectTypeForeignTable,
			sharing.SharedDataObjectDataObjectTypeMaterializedView,
			sharing.SharedDataObjectDataObjectTypeStreamingTable,
			sharing.SharedDataObjectDataObjectTypeView:
			result.Tables = append(result.Tables, sharing.Table{
				Name: asset, Schema: schema, Share: name, Comment: obj.Comment,
			})
		case sharing.SharedDataObjectDataObjectTypeVolume:
			result.Volumes = append(result.Volumes, sharing.Volume{
				Name: asset, Schema: schema, Share: name, Comment: obj.Comment,
			})
		case sharing.SharedDataObjectDataObjectTypeFunction,
			sharing.SharedDataObjectDataObjectTypeModel,
			sharing.SharedDataObjectDataObjectTypeFeatureSpec:
			var kind sharing.SharedSecurableKind
			switch obj.DataObjectType {
			case sharing.SharedDataObjectDataObjectTypeModel:
				kind = sharing.SharedSecurableKindFunctionRegisteredModel
			case sharing.SharedDataObjectDataObjectTypeFeatureSpec:
				kind = sharing.SharedSecurableKindFunctionFeatureSpec
			default:
				kind = sharing.SharedSecurableKindFunctionStandard
			}
			result.Functions = append(result.Functions, sharing.DeltaSharingFunction{
				Name: asset, Schema: schema, Share: name, Comment: obj.Comment,
				SecurableKind: kind,
			})
		case sharing.SharedDataObjectDataObjectTypeSchema:
			// The fake only lists individually shared assets.
			continue
		case sharing.SharedDataObjectDataObjectTypeNotebookFile:
			result.Notebooks = append(result.Notebooks, sharing.NotebookFile{
				Name: cmp.Or(alias, obj.Name), Share: name, Comment: obj.Comment,
			})
		case sharing.SharedDataObjectDataObjectTypeSkill:
			result.Skills = append(result.Skills, sharing.Skill{
				Name: asset, Schema: schema, Share: name, Comment: obj.Comment,
			})
		}
	}
	q := req.URL.Query()
	result.Tables = limitAssets(result.Tables, q.Get("table_max_results"))
	result.Volumes = limitAssets(result.Volumes, q.Get("volume_max_results"))
	result.Functions = limitAssets(result.Functions, q.Get("function_max_results"))
	result.Notebooks = limitAssets(result.Notebooks, q.Get("notebook_max_results"))
	result.Skills = limitAssets(result.Skills, q.Get("skill_max_results"))
	return Response{Body: result}
}

func (s *FakeWorkspace) providerShareStatuses(req Request) Response {
	defer s.LockUnlock()()

	share, err := s.providerShare(req)
	if err != nil {
		return *err
	}
	p := s.providers[req.Vars["provider"]].info
	_, enabled := s.distributionRegions(share)[p.Cloud+":"+p.Region]
	var items []sharing.ProviderShareAssetGlobalDistributionStatus
	if enabled {
		for _, status := range share.statuses() {
			if status.DataObjectType == sharing.SharedDataObjectDataObjectTypeTable ||
				status.DataObjectType == sharing.SharedDataObjectDataObjectTypeView {
				items = append(items, sharing.ProviderShareAssetGlobalDistributionStatus{
					DataObjectType:     status.DataObjectType,
					SharedAs:           status.SharedAs,
					LastReplicatedTime: status.LastReplicatedTime,
					State:              status.State,
				})
			}
		}
	}
	page, next, err := pageByOffset(req, items, "page_size")
	if err != nil {
		return *err
	}
	return Response{Body: sharing.ListProviderShareAssetGlobalDistributionStatusesResponse{
		AssetGlobalDistributionStatuses: page,
		GlobalDistributionEnabled:       enabled,
		NextPageToken:                   next,
		ForceSendFields:                 []string{"GlobalDistributionEnabled"},
	}}
}
