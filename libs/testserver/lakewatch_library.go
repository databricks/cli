package testserver

import (
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/lakewatch"
)

type builtinParser struct {
	info     lakewatch.BuiltinParser
	versions []lakewatch.BuiltinParserVersion
}

// The published library has stable IDs across workspaces. Only GET includes the
// version specs and rule templates.
func newLakewatchState() lakewatchState {
	state := lakewatchState{
		datasources: make(map[string]lakewatch.Datasource),
		rules:       make(map[string]lakewatch.Rule),
		parsers:     make(map[string]*lakewatchParser),
		builtins:    make(map[string]builtinParser),
		content:     make(map[string]lakewatch.ContentLibraryRule),
	}
	for _, source := range []struct {
		id   string
		name string
	}{
		{id: "11111111-1111-4111-8111-111111111111", name: "audit"},
		{id: "22222222-2222-4222-8222-222222222222", name: "access"},
	} {
		name := "builtin-parsers/" + source.id
		versions := []lakewatch.BuiltinParserVersion{
			{
				Name:        name + "/versions/1",
				Version:     1,
				Description: "Parse " + source.name + " events.",
				Spec:        "fields: [event_time, action]",
			},
			{
				Name:        name + "/versions/2",
				Version:     2,
				Description: "Include the event principal.",
				Spec:        "fields: [event_time, action, principal]",
			},
		}
		state.builtins[source.id] = builtinParser{
			info: lakewatch.BuiltinParser{
				Name:          name,
				ParserId:      source.id,
				ParserName:    source.name,
				LatestVersion: int64(len(versions)),
				Tags: []lakewatch.ParserTag{
					{Key: "log_source", Value: source.name},
				},
			},
			versions: versions,
		}
	}
	for _, entry := range []struct {
		id     string
		action string
	}{
		{id: "33333333-3333-4333-8333-333333333333", action: "login"},
		{id: "44444444-4444-4444-8444-444444444444", action: "logout"},
	} {
		state.content[entry.id] = lakewatch.ContentLibraryRule{
			Name:              "content-library/rules/" + entry.id,
			ContentResourceId: entry.id,
			Resource:          "audit_" + entry.action,
			DisplayName:       "Audit " + entry.action,
			RuleType:          lakewatch.ContentLibraryRuleRuleTypeScheduled,
			Severity:          "Informational",
			Template: &lakewatch.ContentLibraryRuleTemplate{
				Batch: &lakewatch.RuleInputBatch{
					Sql: &lakewatch.RuleInputBatchSql{
						Query: "SELECT * FROM audit WHERE action = '" + entry.action + "'",
					},
				},
				Schedule: &lakewatch.RuleSchedule{AtLeastEvery: "1h"},
				Output:   &lakewatch.RuleOutput{Summary: "User " + entry.action},
				Fidelity: lakewatch.RuleFidelityFidelityHigh,
			},
		}
	}
	return state
}

func listBuiltinParsers(req Request) any {
	var items []lakewatch.BuiltinParser
	for _, p := range listChildren(req.Workspace.lakewatch.builtins, "") {
		items = append(items, p.info)
	}
	return lakewatchPage(req, "builtin_parsers", items)
}

func getBuiltinParser(req Request) any {
	p, ok := req.Workspace.lakewatch.builtins[req.Vars["id"]]
	if !ok {
		return lakewatchNotFound(req)
	}
	return p.info
}

func listBuiltinParserVersions(req Request) any {
	p, ok := req.Workspace.lakewatch.builtins[req.Vars["id"]]
	if !ok {
		return lakewatchNotFound(req)
	}
	versions := slices.Clone(p.versions)
	for i := range versions {
		versions[i].Spec = ""
	}
	return lakewatchPage(req, "builtin_parser_versions", versions)
}

func getBuiltinParserVersion(req Request) any {
	p, ok := req.Workspace.lakewatch.builtins[req.Vars["id"]]
	if !ok {
		return lakewatchNotFound(req)
	}
	number := p.info.LatestVersion
	if raw := req.Vars["version"]; raw != "latest" {
		var err error
		number, err = strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return lakewatchInvalid("Expected a version number or latest.")
		}
	}
	if number < 1 || number > int64(len(p.versions)) {
		return lakewatchNotFound(req)
	}
	version := p.versions[number-1]
	version.ParserName = p.info.ParserName
	version.Tags = p.info.Tags
	return version
}

func listContentLibraryRules(req Request) any {
	rules := listChildren(req.Workspace.lakewatch.content, "")
	for i := range rules {
		rules[i].Template = nil
	}
	return lakewatchPage(req, "content_library_rules", rules)
}

func getContentLibraryRule(req Request) any {
	rule, ok := req.Workspace.lakewatch.content[req.Vars["id"]]
	if !ok {
		return lakewatchNotFound(req)
	}
	return rule
}
