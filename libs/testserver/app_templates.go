package testserver

import (
	"encoding/json"
	"regexp"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/apps"
)

var appTemplateName = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[a-zA-Z0-9_[:space:]-]+$`)
})

func saveAppTemplate(req Request) any {
	var template apps.CustomTemplate
	if err := json.Unmarshal(req.Body, &template); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	name := req.Vars["name"]
	if name != "" {
		if template.Name != "" && name != template.Name {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"The template name cannot be changed.")
		}
		template.Name = name
	}
	if !appTemplateName().MatchString(template.Name) || template.GitRepo == "" ||
		template.Path == "" || template.GitProvider == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"A template requires a name, Git repository, path and provider.")
	}
	if template.Manifest.Name == "" || template.Manifest.Version != 1 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"A template manifest requires a name and version 1.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	previous, exists := s.appTemplates[template.Name]
	if name == "" {
		if exists {
			return apiError(409, "ALREADY_EXISTS",
				"App template already exists: "+template.Name)
		}
		template.Creator = s.CurrentUser().UserName
	} else {
		if !exists {
			return resourceNotFound[apps.CustomTemplate](name)
		}
		template.Creator = previous.Creator
	}
	s.appTemplates[template.Name] = template
	return template
}

func deleteAppTemplate(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := req.Vars["name"]
	template, ok := s.appTemplates[name]
	if !ok {
		return resourceNotFound[apps.CustomTemplate](name)
	}
	delete(s.appTemplates, name)
	return template
}

func listAppTemplates(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	page, next, err := pageByOffset(req, listChildren(s.appTemplates, ""), "page_size")
	if err != nil {
		return *err
	}
	return apps.ListCustomTemplatesResponse{Templates: page, NextPageToken: next}
}
