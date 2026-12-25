package testserver

import (
	"cmp"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/lakewatch"
)

func createLakewatchDatasource(req Request) any {
	var input lakewatch.Datasource
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return lakewatchInvalid(err.Error())
	}
	if input.CatalogName == "" || input.SchemaName == "" || input.DatasourceName == "" {
		return lakewatchInvalid("catalog_name, schema_name and datasource_name are required.")
	}
	if strings.TrimSpace(input.WarehouseId) == "" {
		return lakewatchInvalid("warehouse_id is required.")
	}
	sources := 0
	if input.Autoloader != nil {
		sources++
	}
	if input.ExistingTable != nil {
		sources++
	}
	if input.UnityCatalogConnection != nil {
		sources++
	}
	if sources != 1 {
		return lakewatchInvalid("Set exactly one ingestion source.")
	}
	if input.Autoloader == nil && len(input.Parsers) == 0 {
		return lakewatchInvalid("At least one parser is required.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	for _, ds := range s.lakewatch.datasources {
		if inUCSchema(ds.CatalogName, ds.SchemaName, input.CatalogName, input.SchemaName) &&
			ds.DatasourceName == input.DatasourceName {
			return lakewatchDuplicate(input.DatasourceName)
		}
	}
	// The warehouse validates the request but is not part of the stored datasource.
	id := req.Workspace.nextUUID()
	now := nowTime(req.Workspace)
	ds := lakewatch.Datasource{
		Name:                    "datasources/" + id,
		DatasourceId:            id,
		DatasourceName:          input.DatasourceName,
		CatalogName:             input.CatalogName,
		SchemaName:              input.SchemaName,
		EffectiveDatasourceName: input.DatasourceName,
		EffectiveCatalogName:    input.CatalogName,
		EffectiveSchemaName:     input.SchemaName,
		Description:             input.Description,
		Annotations:             input.Annotations,
		ComputeMode:             input.ComputeMode,
		Autoloader:              input.Autoloader,
		ExistingTable:           input.ExistingTable,
		UnityCatalogConnection:  input.UnityCatalogConnection,
		Parsers:                 input.Parsers,
		Schedule:                input.Schedule,
		RunAsPrincipal:          input.RunAsPrincipal,
		EventRecoveryQueue:      input.EventRecoveryQueue,
		HealthChecks:            input.HealthChecks,
		CreateTime:              now,
		UpdateTime:              now,
		Version:                 1,
		Etag:                    req.Workspace.nextUUID(),
	}
	ds.EffectiveRunAsPrincipal = cmp.Or(input.RunAsPrincipal, s.CurrentUser().UserName)
	s.lakewatch.datasources[id] = ds
	return ds
}

func lakewatchDatasourceByID(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	ds, ok := s.lakewatch.datasources[id]
	if !ok {
		return lakewatchNotFound(req)
	}
	if req.Method == http.MethodDelete {
		delete(s.lakewatch.datasources, id)
		return Response{}
	}
	return ds
}

func listLakewatchDatasources(req Request) any {
	scope, invalid := lakewatchListScope(req, "datasource_name")
	if invalid != nil {
		return *invalid
	}
	s := req.Workspace
	defer s.LockUnlock()()

	// BASIC lists only identity and UC location. FULL keeps the effective datasource
	// name, but only single-resource reads resolve the catalog, schema and principal.
	basic := req.URL.Query().Get("view") == "DATASOURCE_VIEW_BASIC"
	var results []any
	for _, ds := range listChildren(s.lakewatch.datasources, "") {
		if !scope.matches(ds.CatalogName, ds.SchemaName, ds.DatasourceName) {
			continue
		}
		if basic {
			results = append(results, map[string]string{
				"name":            ds.Name,
				"datasource_id":   ds.DatasourceId,
				"datasource_name": ds.DatasourceName,
				"catalog_name":    ds.CatalogName,
				"schema_name":     ds.SchemaName,
			})
			continue
		}
		ds.EffectiveCatalogName = ""
		ds.EffectiveSchemaName = ""
		ds.EffectiveRunAsPrincipal = ""
		results = append(results, ds)
	}
	return lakewatchPage(req, "datasources", results)
}

func createLakewatchRule(req Request) any {
	var input lakewatch.Rule
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return lakewatchInvalid(err.Error())
	}
	if input.CatalogName == "" || input.SchemaName == "" || input.RuleName == "" {
		return lakewatchInvalid("catalog_name, schema_name and rule_name are required.")
	}
	if input.Severity == "" || input.Fidelity == "" {
		return lakewatchInvalid("severity and fidelity are required.")
	}
	if (input.Batch == nil) == (input.Streaming == nil) {
		return lakewatchInvalid("Set exactly one of batch or streaming.")
	}
	if input.Batch != nil && input.Schedule == nil {
		return lakewatchInvalid("A batch rule requires a schedule.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	for _, rule := range s.lakewatch.rules {
		if inUCSchema(rule.CatalogName, rule.SchemaName, input.CatalogName, input.SchemaName) &&
			rule.RuleName == input.RuleName {
			return lakewatchDuplicate(input.RuleName)
		}
	}
	id := req.Workspace.nextUUID()
	now := nowTime(req.Workspace)
	rule := lakewatch.Rule{
		Name:                    "rules/" + id,
		RuleId:                  id,
		RuleName:                input.RuleName,
		CatalogName:             input.CatalogName,
		SchemaName:              input.SchemaName,
		EffectiveRuleName:       input.RuleName,
		EffectiveCatalogName:    input.CatalogName,
		EffectiveSchemaName:     input.SchemaName,
		Annotations:             input.Annotations,
		Batch:                   input.Batch,
		Category:                input.Category,
		ContentResourceId:       input.ContentResourceId,
		Deduplication:           input.Deduplication,
		DeduplicationTimeWindow: input.DeduplicationTimeWindow,
		Description:             input.Description,
		Fidelity:                input.Fidelity,
		//nolint:misspell // The SDK names this field after MITRE ATT&CK.
		Mitre:               input.Mitre,
		Objective:           input.Objective,
		OriginalContentPack: input.OriginalContentPack,
		Output:              input.Output,
		References:          input.References,
		RunAsPrincipal:      input.RunAsPrincipal,
		Runbook:             input.Runbook,
		Schedule:            input.Schedule,
		Severity:            input.Severity,
		Streaming:           input.Streaming,
		SuppressUntilTime:   input.SuppressUntilTime,
		Timerange:           input.Timerange,
		CreateTime:          now,
		UpdateTime:          now,
		Version:             1,
		Etag:                req.Workspace.nextUUID(),
	}
	rule.EffectiveRunAsPrincipal = cmp.Or(input.RunAsPrincipal, s.CurrentUser().UserName)
	s.lakewatch.rules[id] = rule
	return rule
}

func lakewatchRuleByID(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	rule, ok := s.lakewatch.rules[id]
	if !ok {
		return lakewatchNotFound(req)
	}
	if req.Method == http.MethodDelete {
		delete(s.lakewatch.rules, id)
		return Response{}
	}
	return rule
}

func listLakewatchRules(req Request) any {
	scope, invalid := lakewatchListScope(req, "rule_name")
	if invalid != nil {
		return *invalid
	}
	s := req.Workspace
	defer s.LockUnlock()()

	// BASIC lists only identity and UC location. FULL includes the effective names,
	// but only single-rule reads resolve the run-as principal.
	basic := req.URL.Query().Get("view") == "RULE_VIEW_BASIC"
	var results []any
	for _, rule := range listChildren(s.lakewatch.rules, "") {
		if !scope.matches(rule.CatalogName, rule.SchemaName, rule.RuleName) {
			continue
		}
		if basic {
			results = append(results, map[string]string{
				"name":         rule.Name,
				"rule_id":      rule.RuleId,
				"rule_name":    rule.RuleName,
				"catalog_name": rule.CatalogName,
				"schema_name":  rule.SchemaName,
			})
			continue
		}
		rule.EffectiveRunAsPrincipal = ""
		results = append(results, rule)
	}
	return lakewatchPage(req, "rules", results)
}
