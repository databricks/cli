package canvas

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/dyn"
)

// verbRule says what an arrow says when the reference it stands for is in a
// field that matches Field, of a resource whose type is one of Types.
type verbRule struct {
	// Types are resource types by their name under "resources". A rule without
	// types applies to every type.
	Types []string

	// Field matches the path of the field within the resource, with every list
	// index written as "[]", for example "tasks[].run_job_task.job_id".
	Field *regexp.Regexp

	// Verb is what the arrow says.
	Verb string

	// VerbOf, if set, is used in place of Verb. It gets the configuration of
	// the resource and the path of the field, and returns "" if the rule does
	// not apply after all.
	VerbOf func(resource any, field dyn.Path) string
}

// verbRules are tried in order; the first that applies gives the verb.
var verbRules = []verbRule{
	{Field: regexp.MustCompile(`^lifecycle\.depends_on`), Verb: "deploys after"},
	{Field: regexp.MustCompile(`^(permissions|grants)\[\]\.`), Verb: "grants access to"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`pipeline_task\.pipeline_id$`), Verb: "runs"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`run_job_task\.job_id$`), Verb: "triggers"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`dashboard_task\.dashboard_id$`), Verb: "refreshes"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`alert_task\.alert_id$`), Verb: "evaluates"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`existing_cluster_id$`), Verb: "runs on"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`^trigger\.job_completion\.`), Verb: "runs after"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`^trigger\.(table_update|model)\.`), Verb: "watches"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`(mlflow_experiment_name|ai_runtime_task\.experiment)$`), Verb: "logs to"},
	{Types: []string{"jobs"}, Field: regexp.MustCompile(`dbt_task\.(catalog|schema)$`), Verb: "writes to"},
	{Types: []string{"job_runs"}, Field: regexp.MustCompile(`^job_id$`), Verb: "runs"},
	{Field: regexp.MustCompile(`warehouse_id$`), Verb: "runs on"},
	{Field: regexp.MustCompile(`policy_id$`), Verb: "uses"},
	{Field: regexp.MustCompile(`instance_pool_id$`), Verb: "draws from"},
	{Types: []string{"pipelines"}, Field: regexp.MustCompile(`^(catalog|schema|target)$`), Verb: "writes to"},
	{Types: []string{"pipelines"}, Field: regexp.MustCompile(`destination_(catalog|schema)$`), Verb: "writes to"},
	{Types: []string{"pipelines"}, Field: regexp.MustCompile(`ingestion_gateway_id$`), Verb: "ingests through"},
	{Types: []string{"pipelines"}, Field: regexp.MustCompile(`^event_log\.`), Verb: "logs to"},
	{Types: []string{"dashboards"}, Field: regexp.MustCompile(`^dataset_(catalog|schema)$`), Verb: "reads"},
	{Types: []string{"genie_agents"}, Field: regexp.MustCompile(`^definition\.resources\.`), Verb: "reads"},
	{Types: []string{"model_serving_endpoints"}, Field: regexp.MustCompile(`(entity_name|model_name)$`), Verb: "serves"},
	{Types: []string{"model_serving_endpoints"}, Field: regexp.MustCompile(`(inference_table_config|auto_capture_config)\.`), Verb: "logs to"},
	{Types: []string{"model_services"}, Field: regexp.MustCompile(`model_serving_endpoint$`), Verb: "routes to"},
	{Types: []string{"model_services", "mcp_services", "model_provider_services"}, Field: regexp.MustCompile(`^parent$`), Verb: "in"},
	{Types: []string{"model_provider_services"}, Field: regexp.MustCompile(`secret_reference\.name$`), Verb: "authenticates with"},
	{Types: []string{"apps"}, Field: regexp.MustCompile(`^resources\[\]\.`), VerbOf: appBindingVerb},
	{Types: []string{"schemas", "volumes", "registered_models", "secrets"}, Field: regexp.MustCompile(`^(catalog_name|schema_name|scope|scope_name)$`), Verb: "in"},
	{Types: []string{"vector_search_indexes", "features", "feature_specs"}, Field: regexp.MustCompile(`^(name|full_name)$`), Verb: "in"},
	{Types: []string{"vector_search_indexes"}, Field: regexp.MustCompile(`^endpoint_name$`), Verb: "served by"},
	{Types: []string{"vector_search_indexes"}, Field: regexp.MustCompile(`source_table$`), Verb: "syncs from"},
	{Types: []string{"vector_search_indexes"}, Field: regexp.MustCompile(`embedding_model_endpoint_name$`), Verb: "embeds with"},
	{Types: []string{"quality_monitors"}, Field: regexp.MustCompile(`^table_name$`), Verb: "monitors"},
	{Types: []string{"quality_monitors"}, Field: regexp.MustCompile(`^output_schema_name$`), Verb: "writes to"},
	{Types: []string{"data_quality_monitors"}, Field: regexp.MustCompile(`^object_id$`), Verb: "monitors"},
	{Types: []string{"materialization_sets"}, Field: regexp.MustCompile(`feature_name$`), Verb: "materializes"},
	{Types: []string{"materialization_sets"}, Field: regexp.MustCompile(`store_config\.(catalog|schema)_name$`), Verb: "writes to"},
	{Types: []string{"database_catalogs"}, Field: regexp.MustCompile(`^database_instance_name$`), Verb: "in"},
	{Types: []string{"synced_database_tables"}, Field: regexp.MustCompile(`^database_instance_name$`), Verb: "syncs to"},
	{Field: regexp.MustCompile(`^parent$`), Verb: "in"},
	{Field: regexp.MustCompile(`^branch$`), Verb: "on"},
	{Types: []string{"postgres_databases"}, Field: regexp.MustCompile(`^role$`), Verb: "owned by"},
}

// freeForm matches fields that hold free text or arbitrary key-value pairs: a
// reference there says nothing about its purpose.
var freeForm = regexp.MustCompile(`(^|\.)(parameters|named_parameters|base_parameters|env|tags|custom_tags|configuration|spark_conf|spark_env_vars|name|display_name|description|comment|query_text)(\.|\[|$)`)

// appBindingVerb is the verb of a reference in an app's resource binding
// ("resources[0].secret.scope"): by the kind of binding, and for some kinds
// by the permission the binding grants.
func appBindingVerb(app any, field dyn.Path) string {
	if len(field) < 3 {
		return ""
	}
	permission := ""
	if binding, ok := valueAt(app, field[:3]).(map[string]any); ok {
		if p, ok := binding["permission"].(string); ok {
			permission = strings.ToUpper(p)
		}
	}
	switch field[2].Key() {
	case "sql_warehouse":
		return "queries"
	case "serving_endpoint", "app":
		return "calls"
	case "secret":
		if strings.Contains(permission, "WRITE") || strings.Contains(permission, "MANAGE") {
			return "writes"
		}
		return "reads"
	case "job":
		if permission == "CAN_VIEW" {
			return "views"
		}
		return "triggers"
	case "experiment":
		if permission == "CAN_READ" {
			return "reads"
		}
		return "logs to"
	case "genie_space":
		return "asks"
	case "uc_securable":
		switch {
		case strings.Contains(permission, "WRITE") || strings.Contains(permission, "MODIFY"):
			return "writes"
		case permission == "EXECUTE":
			return "executes"
		case strings.HasPrefix(permission, "USE"):
			return "uses"
		default:
			return "reads"
		}
	case "database", "postgres":
		return "connects to"
	default:
		return ""
	}
}

// pageVerb is the verb of one reference as the page embeds it.
type pageVerb struct {
	Verb string `json:"verb"`

	// Generic is set for a verb that says only that there is a reference:
	// "uses", or "references" for a reference in free text. The page shows
	// a specific verb of an arrow before a generic one.
	Generic bool `json:"generic"`
}

var listIndex = regexp.MustCompile(`\[\d+\]`)

// verbFor returns the verb of a reference in field of a resource of type typ,
// whose configuration is resource.
func verbFor(typ string, resource any, field dyn.Path) pageVerb {
	pattern := listIndex.ReplaceAllString(field.String(), "[]")
	for _, rule := range verbRules {
		if len(rule.Types) > 0 && !slices.Contains(rule.Types, typ) {
			continue
		}
		if !rule.Field.MatchString(pattern) {
			continue
		}
		verb := rule.Verb
		if rule.VerbOf != nil {
			verb = rule.VerbOf(resource, field)
		}
		if verb != "" {
			return pageVerb{Verb: verb}
		}
	}
	if freeForm.MatchString(pattern) {
		return pageVerb{Verb: "references", Generic: true}
	}
	return pageVerb{Verb: "uses", Generic: true}
}

// verbsForPage returns the verb of every reference to a resource that is made
// from within a resource, keyed by the path that holds the reference. bundle
// is the configuration the page embeds, with its __references.
func verbsForPage(bundle any) (map[string]pageVerb, error) {
	out := map[string]pageVerb{}
	config, _ := bundle.(map[string]any)
	refs, _ := config["__references"].(map[string]any)
	byResource, _ := refs["resources"].(map[string]any)
	for _, paths := range byResource {
		list, _ := paths.([]any)
		for _, item := range list {
			path, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("a path in __references.resources is not a string: %v", item)
			}
			p, err := dyn.NewPathFromString(path)
			if err != nil {
				return nil, err
			}
			// A reference from outside the resources, such as from a variable,
			// is not drawn as an arrow.
			if len(p) < 3 || p[0].Key() != "resources" {
				continue
			}
			typ := p[1].Key()
			out[path] = verbFor(typ, valueAt(bundle, p[:3]), p[3:])
		}
	}
	return out, nil
}

// valueAt returns the value at path in v, a tree of maps and lists as
// encoding/json decodes it, or nil if there is none.
func valueAt(v any, path dyn.Path) any {
	for _, c := range path {
		if c.Key() != "" {
			m, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = m[c.Key()]
			continue
		}
		list, ok := v.([]any)
		if !ok || c.Index() >= len(list) {
			return nil
		}
		v = list[c.Index()]
	}
	return v
}
