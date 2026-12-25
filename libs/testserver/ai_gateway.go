package testserver

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"go.yaml.in/yaml/v4"
)

func aiGatewaySchema(parent string) (string, bool) {
	name, ok := strings.CutPrefix(parent, "schemas/")
	parts := strings.Split(name, ".")
	return name, ok && len(parts) == 2 && parts[0] != "" && parts[1] != ""
}

// Unity Catalog matches schema names case-insensitively.
func aiGatewayPage[T any](req Request, items map[string]T) ([]T, string, *Response) {
	parent, ok := aiGatewaySchema(req.URL.Query().Get("parent"))
	if !ok {
		err := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Expected parent in the form schemas/{catalog}.{schema}")
		return nil, "", &err
	}
	prefix := strings.ToLower(parent) + "."
	var matches []T
	for _, key := range slices.Sorted(maps.Keys(items)) {
		if strings.HasPrefix(strings.ToLower(key), prefix) {
			matches = append(matches, items[key])
		}
	}
	return pageByOffset(req, matches, "page_size")
}

func (s *FakeWorkspace) ModelServicesList(req Request) Response {
	defer s.LockUnlock()()

	page, token, invalid := aiGatewayPage(req, s.ModelServices)
	if invalid != nil {
		return *invalid
	}
	if req.URL.Query().Get("view") != "FULL" {
		for i, service := range page {
			if service.Config != nil {
				config := *service.Config
				config.Routing = nil
				config.InferenceTable = nil
				page[i].Config = &config
			}
		}
	}
	return Response{Body: catalog.ListModelServicesResponse{
		ModelServices: page,
		NextPageToken: token,
	}}
}

func (s *FakeWorkspace) ModelProviderServicesList(req Request) Response {
	defer s.LockUnlock()()

	page, token, invalid := aiGatewayPage(req, s.ModelProviderServices)
	if invalid != nil {
		return *invalid
	}
	if req.URL.Query().Get("view") != "FULL" {
		for i, service := range page {
			if service.Config != nil {
				config := *service.Config
				config.InferenceTable = nil
				page[i].Config = &config
			}
		}
	}
	return Response{Body: catalog.ListModelProviderServicesResponse{
		ModelProviderServices: page,
		NextPageToken:         token,
	}}
}

func skillKey(name string) string {
	return strings.ToLower(name)
}

func skillDirectory(name string) string {
	return "/Skills/" + strings.ReplaceAll(name, ".", "/")
}

func (s *FakeWorkspace) SkillsCreate(req Request) Response {
	defer s.LockUnlock()()

	var input catalog.Skill
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	query := req.URL.Query()
	schema, ok := aiGatewaySchema(query.Get("parent"))
	id := query.Get("skill_id")
	if !ok || id == "" || strings.ContainsAny(id, ". /%") {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Invalid skill name")
	}
	key := skillKey(schema + "." + id)
	if _, ok := s.Skills[key]; ok {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Skill "+key+" already exists")
	}

	user := s.CurrentUser().UserName
	skill := catalog.Skill{
		Name:           "skills/" + key,
		Comment:        input.Comment,
		CreateTime:     nowTime(s),
		CreatedBy:      user,
		UpdatedBy:      user,
		EffectiveOwner: user,
		MetastoreId:    TestMetastore.MetastoreId,
	}
	s.AddDirectory(skillDirectory(key))
	s.Skills[key] = skill
	return Response{Body: skill}
}

func (s *FakeWorkspace) SkillsList(req Request) Response {
	defer s.LockUnlock()()

	page, token, invalid := aiGatewayPage(req, s.Skills)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListSkillsResponse{Skills: page, NextPageToken: token}}
}

func (s *FakeWorkspace) SkillsFinalize(name string) Response {
	defer s.LockUnlock()()

	skill, ok := s.Skills[name]
	if !ok {
		return resourceNotFound[catalog.Skill](name)
	}
	file, ok := s.File(skillDirectory(name) + "/SKILL.md")
	if !ok {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Missing SKILL.md")
	}
	var metadata struct {
		Name        string
		Description string
	}
	content := strings.ReplaceAll(string(file.Data), "\r\n", "\n")
	body, opened := strings.CutPrefix(content, "---\n")
	header, _, closed := strings.Cut(body, "\n---")
	if !opened || !closed || yaml.Unmarshal([]byte(header), &metadata) != nil ||
		metadata.Name == "" || strings.TrimSpace(metadata.Description) == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"SKILL.md requires a name and description in its YAML frontmatter")
	}

	skill.BundleName = metadata.Name
	skill.Description = metadata.Description
	skill.FinalizeTime = nowTime(s)
	skill.UpdateTime = skill.FinalizeTime
	skill.UpdatedBy = s.CurrentUser().UserName
	s.Skills[name] = skill
	return Response{Body: skill}
}
