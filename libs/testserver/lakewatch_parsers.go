package testserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/lakewatch"
)

// Parser.spec is input-only. Create, get and list omit it, so the classic SDK
// prints an empty string. GetParserVersion returns the stored spec.
type parserInfo struct {
	Name                 string        `json:"name"`
	ParserID             string        `json:"parser_id"`
	ParserName           string        `json:"parser_name"`
	CatalogName          string        `json:"catalog_name"`
	SchemaName           string        `json:"schema_name"`
	EffectiveCatalogName string        `json:"effective_catalog_name"`
	EffectiveSchemaName  string        `json:"effective_schema_name"`
	CreateTime           *sdktime.Time `json:"create_time"`
	LatestVersion        int64         `json:"latest_version,omitempty"`
}

// ListParserVersions returns version metadata without the spec.
type parserVersionInfo struct {
	Name        string        `json:"name"`
	Version     int64         `json:"version"`
	Description string        `json:"description,omitempty"`
	CreateTime  *sdktime.Time `json:"create_time"`
}

type lakewatchParser struct {
	info     parserInfo
	versions []lakewatch.ParserVersion
	// Deleting the newest version moves latest back but never frees its number.
	lastAssigned int64
}

func (p *lakewatchParser) appendSpec(s *FakeWorkspace, spec, description string) lakewatch.ParserVersion {
	p.lastAssigned++
	p.info.LatestVersion = p.lastAssigned
	version := lakewatch.ParserVersion{
		Name:        p.info.Name + "/versions/" + strconv.FormatInt(p.lastAssigned, 10),
		Version:     p.lastAssigned,
		Spec:        spec,
		Description: description,
		CreateTime:  nowTime(s),
	}
	p.versions = append(p.versions, version)
	return version
}

func createLakewatchParser(req Request) any {
	var input lakewatch.Parser
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return lakewatchInvalid(err.Error())
	}
	if input.CatalogName == "" || input.SchemaName == "" || input.ParserName == "" ||
		strings.TrimSpace(input.Spec) == "" {
		return lakewatchInvalid("catalog_name, schema_name, parser_name and spec are required.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	for _, p := range s.lakewatch.parsers {
		if inUCSchema(p.info.CatalogName, p.info.SchemaName,
			input.CatalogName, input.SchemaName) && p.info.ParserName == input.ParserName {
			return lakewatchDuplicate(input.ParserName)
		}
	}

	id := req.Workspace.nextUUID()
	p := &lakewatchParser{info: parserInfo{
		Name:                 "parsers/" + id,
		ParserID:             id,
		ParserName:           input.ParserName,
		CatalogName:          input.CatalogName,
		SchemaName:           input.SchemaName,
		EffectiveCatalogName: input.CatalogName,
		EffectiveSchemaName:  input.SchemaName,
	}}
	first := p.appendSpec(req.Workspace, input.Spec, input.Description)
	p.info.CreateTime = first.CreateTime
	s.lakewatch.parsers[id] = p
	return p.info
}

func listLakewatchParsers(req Request) any {
	scope, invalid := lakewatchListScope(req, "parser_name")
	if invalid != nil {
		return *invalid
	}
	s := req.Workspace
	defer s.LockUnlock()()

	var results []parserInfo
	for _, p := range listChildren(s.lakewatch.parsers, "") {
		if scope.matches(p.info.CatalogName, p.info.SchemaName, p.info.ParserName) {
			results = append(results, p.info)
		}
	}
	return lakewatchPage(req, "parsers", results)
}

func (l *lakewatchState) parserInUse(id, version string) bool {
	for _, ds := range l.datasources {
		for _, ref := range ds.Parsers {
			if ref.Id == id && (version == "" || ref.Version == version) {
				return true
			}
		}
	}
	return false
}

func lakewatchParserByID(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	p, ok := s.lakewatch.parsers[id]
	if !ok {
		return lakewatchNotFound(req)
	}
	if req.Method == http.MethodDelete {
		if s.lakewatch.parserInUse(id, "") {
			return apiError(http.StatusConflict, "FAILED_PRECONDITION",
				"A datasource references this parser.")
		}
		delete(s.lakewatch.parsers, id)
		return Response{}
	}
	return p.info
}

func createParserVersion(req Request) any {
	var input lakewatch.ParserVersion
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return lakewatchInvalid(err.Error())
	}
	if strings.TrimSpace(input.Spec) == "" {
		return lakewatchInvalid("spec is required.")
	}
	s := req.Workspace
	defer s.LockUnlock()()

	p, ok := s.lakewatch.parsers[req.Vars["id"]]
	if !ok {
		return lakewatchNotFound(req)
	}
	return p.appendSpec(req.Workspace, input.Spec, input.Description)
}

func listParserVersions(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	p, ok := s.lakewatch.parsers[req.Vars["id"]]
	if !ok {
		return lakewatchNotFound(req)
	}
	var versions []parserVersionInfo
	for _, v := range p.versions {
		versions = append(versions, parserVersionInfo{
			Name:        v.Name,
			Version:     v.Version,
			Description: v.Description,
			CreateTime:  v.CreateTime,
		})
	}
	return lakewatchPage(req, "parser_versions", versions)
}

func parserVersionByNumber(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	p, ok := s.lakewatch.parsers[id]
	if !ok {
		return lakewatchNotFound(req)
	}
	raw := req.Vars["version"]
	number, err := strconv.ParseInt(raw, 10, 64)
	if req.Method == http.MethodDelete {
		if err != nil || number < 1 || strconv.FormatInt(number, 10) != raw {
			return lakewatchInvalid("Delete requires an explicit version number.")
		}
	} else if raw == "latest" {
		number = p.info.LatestVersion
	} else if err != nil {
		return lakewatchInvalid("Expected a version number or latest.")
	}

	i := slices.IndexFunc(p.versions, func(v lakewatch.ParserVersion) bool {
		return v.Version == number
	})
	if i < 0 {
		return lakewatchNotFound(req)
	}
	if req.Method == http.MethodGet {
		version := p.versions[i]
		version.ParserName = p.info.ParserName
		return version
	}
	if s.lakewatch.parserInUse(id, raw) {
		return apiError(http.StatusConflict, "FAILED_PRECONDITION",
			"A datasource references this parser version.")
	}
	p.versions = slices.Delete(p.versions, i, i+1)
	p.info.LatestVersion = 0
	if n := len(p.versions); n > 0 {
		p.info.LatestVersion = p.versions[n-1].Version
	}
	return Response{}
}
