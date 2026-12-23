package testserver

import (
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/lakewatch"
)

const lakewatchPath = "/api/2.0/lakewatch/"

func registerLakewatchHandlers(server *Server) {
	const base = lakewatchPath
	server.Handle("POST", base+"datasources", createLakewatchDatasource)
	server.Handle("GET", base+"datasources", listLakewatchDatasources)
	server.Handle("GET", base+"datasources/{id}", lakewatchDatasourceByID)
	server.Handle("DELETE", base+"datasources/{id}", lakewatchDatasourceByID)
	server.Handle("POST", base+"rules", createLakewatchRule)
	server.Handle("GET", base+"rules", listLakewatchRules)
	server.Handle("GET", base+"rules/{id}", lakewatchRuleByID)
	server.Handle("DELETE", base+"rules/{id}", lakewatchRuleByID)

	server.Handle("POST", base+"parsers", createLakewatchParser)
	server.Handle("GET", base+"parsers", listLakewatchParsers)
	server.Handle("GET", base+"parsers/{id}", lakewatchParserByID)
	server.Handle("DELETE", base+"parsers/{id}", lakewatchParserByID)
	const versions = base + "parsers/{id}/versions"
	server.Handle("POST", versions, createParserVersion)
	server.Handle("GET", versions, listParserVersions)
	server.Handle("GET", versions+"/{version}", parserVersionByNumber)
	server.Handle("DELETE", versions+"/{version}", parserVersionByNumber)

	server.Handle("GET", base+"builtin-parsers", listBuiltinParsers)
	server.Handle("GET", base+"builtin-parsers/{id}", getBuiltinParser)
	const builtinVersions = base + "builtin-parsers/{id}/versions"
	server.Handle("GET", builtinVersions, listBuiltinParserVersions)
	server.Handle("GET", builtinVersions+"/{version}", getBuiltinParserVersion)
	server.Handle("GET", base+"content-library/rules", listContentLibraryRules)
	server.Handle("GET", base+"content-library/rules/{id}", getContentLibraryRule)

	for _, name := range []string{
		"alertConfig", "commonConfig", "datasourceConfig", "ruleConfig",
	} {
		server.Handle("GET", base+"catalogs/{catalog}/"+name, getLakewatchConfig)
	}
}

type lakewatchState struct {
	datasources map[string]lakewatch.Datasource
	rules       map[string]lakewatch.Rule
	parsers     map[string]*lakewatchParser
	builtins    map[string]builtinParser
	content     map[string]lakewatch.ContentLibraryRule
}

func lakewatchInvalid(message string) Response {
	return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", message)
}

func lakewatchNotFound(req Request) Response {
	name := strings.TrimPrefix(req.URL.Path, lakewatchPath)
	return apiError(http.StatusNotFound, "NOT_FOUND", name+" does not exist.")
}

func lakewatchDuplicate(name string) Response {
	return apiError(http.StatusConflict, "ALREADY_EXISTS", name+" already exists.")
}

func lakewatchPage[T any](req Request, field string, items []T) any {
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	body := map[string]any{field: page}
	if token != "" {
		body["next_page_token"] = token
	}
	return body
}

// Lakewatch scopes lists to one catalog, optionally a schema and an exact name.
type lakewatchScope struct {
	catalog string
	schema  string
	name    string
}

func lakewatchListScope(req Request, field string) (lakewatchScope, *Response) {
	q := req.URL.Query()
	scope := lakewatchScope{catalog: q.Get("catalog_name"), schema: q.Get("schema_name")}
	if scope.catalog == "" {
		resp := lakewatchInvalid("catalog_name is required.")
		return scope, &resp
	}
	if filter := q.Get("filter"); filter != "" {
		key, value, _ := strings.Cut(filter, "=")
		name, err := strconv.Unquote(strings.TrimSpace(value))
		if err != nil || strings.TrimSpace(key) != field || name == "" {
			resp := lakewatchInvalid("Expected a comparison on " + field + ".")
			return scope, &resp
		}
		scope.name = name
	}
	return scope, nil
}

func (s lakewatchScope) matches(catalog, schema, name string) bool {
	return s.catalog == catalog && (s.schema == "" || s.schema == schema) &&
		(s.name == "" || s.name == name)
}

func getLakewatchConfig(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	catalog, ok := s.Catalogs[req.Vars["catalog"]]
	if !ok {
		return ucDoesNotExist("CATALOG_DOES_NOT_EXIST", "Catalog", req.Vars["catalog"])
	}
	name := strings.TrimPrefix(req.URL.Path, lakewatchPath)
	etag := strconv.FormatInt(catalog.CreatedAt, 10)
	// Config reads return disabled exports and per-resource permissions as explicit
	// false values. ForceSendFields keeps the SDK from omitting them.
	switch path.Base(name) {
	case "alertConfig":
		off := &lakewatch.ExportConfig{ForceSendFields: []string{"Enabled"}}
		return lakewatch.AlertConfig{
			Name:    name,
			Etag:    etag,
			Version: 1,
			EffectiveDefaultSecurityAlertCollationWindow: "1h",
			EffectiveDefaultSystemAlertCollationWindow:   "1d",
			SecurityAlertExportConfig:                    off,
			SystemAlertExportConfig:                      off,
		}
	case "commonConfig":
		return lakewatch.CommonConfig{
			Name:            name,
			Etag:            etag,
			Version:         1,
			ForceSendFields: []string{"PerResourcePermissionsEnabled"},
		}
	case "datasourceConfig":
		return lakewatch.DatasourceConfig{
			Name:               name,
			Etag:               etag,
			Version:            1,
			DefaultComputeMode: lakewatch.DatasourceComputeModeDsComputePerformanceOptimized,
		}
	case "ruleConfig":
		return lakewatch.RuleConfig{
			Name:    name,
			Etag:    etag,
			Version: 1,
			EffectiveDetectionCategories: []string{
				"Static Signature", "Fuzzy Signature", "Behavioral",
				"Statistical", "Learning (AI/ML)",
			},
		}
	}
	return lakewatchNotFound(req)
}
