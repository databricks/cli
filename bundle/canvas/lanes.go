package canvas

import "github.com/databricks/cli/bundle/config"

// lane is a product area. The page draws one column for every lane that has
// resources.
type lane struct {
	// ID names the lane in the page's data and in its styles: the color of
	// the lane is the variable --lane-<ID> in canvas.css.
	ID string

	// Label is the heading of the lane, and Sub the smaller text next to it.
	Label string
	Sub   string

	// Row is "top" for the lanes that stand side by side, and "bottom" for
	// the lanes underneath them, which hold what the others run on.
	Row string

	// Types are the resource types of the lane, by their name under
	// "resources", in the order the page puts their resources in by default.
	Types []string
}

// lanes are the lanes in the order the page draws them. Every resource type
// that a bundle can define is in one of them.
var lanes = []lane{
	{
		ID: "data", Label: "Data", Sub: "Unity Catalog", Row: "top",
		Types: []string{
			"catalogs",
			"external_locations",
			"schemas",
			"volumes",
			"quality_monitors",
			"data_quality_monitors",
			"database_instances",
			"database_catalogs",
			"synced_database_tables",
			"postgres_projects",
			"postgres_branches",
			"postgres_endpoints",
			"postgres_databases",
			"postgres_roles",
			"postgres_catalogs",
			"postgres_synced_tables",
			"postgres_snapshot_schedules",
			"postgres_data_apis",
		},
	},
	{
		ID: "lakeflow", Label: "Lakeflow", Sub: "Jobs & Pipelines", Row: "top",
		Types: []string{
			"pipelines",
			"jobs",
			"job_runs",
		},
	},
	{
		ID: "ml", Label: "AI / ML", Sub: "Models & Serving", Row: "top",
		Types: []string{
			"experiments",
			"registered_models",
			"models",
			"model_serving_endpoints",
			"features",
			"feature_specs",
			"materialization_sets",
			"vector_search_endpoints",
			"vector_search_indexes",
			"model_services",
			"mcp_services",
			"model_provider_services",
		},
	},
	{
		ID: "analytics", Label: "Analytics", Sub: "SQL & BI", Row: "top",
		Types: []string{
			"dashboards",
			"alerts",
			"genie_spaces",
			"genie_agents",
		},
	},
	{
		ID: "apps", Label: "Apps", Sub: "Databricks Apps", Row: "top",
		Types: []string{
			"apps",
		},
	},
	{
		ID: "compute", Label: "Compute", Row: "bottom",
		Types: []string{
			"sql_warehouses",
			"clusters",
			"cluster_policies",
			"instance_pools",
		},
	},
	{
		ID: "security", Label: "Security", Row: "bottom",
		Types: []string{
			"secret_scopes",
			"secrets",
		},
	},
	// Where the page puts a resource whose type is in no lane.
	{ID: "other", Label: "Other", Row: "bottom"},
}

// pageLane is a lane as the page embeds it.
type pageLane struct {
	ID    string     `json:"id"`
	Label string     `json:"label"`
	Sub   string     `json:"sub"`
	Row   string     `json:"row"`
	Types []pageType `json:"types"`
}

// pageType is a resource type as the page embeds it.
type pageType struct {
	// Name is the name of the type under "resources".
	Name string `json:"name"`

	// Label is what the page calls one resource of the type.
	Label string `json:"label"`
}

// lanesForPage returns the lanes with the label of each of their resource
// types: the title the CLI has for the type.
func lanesForPage() []pageLane {
	descriptions := config.SupportedResources()
	out := make([]pageLane, 0, len(lanes))
	for _, l := range lanes {
		types := make([]pageType, 0, len(l.Types))
		for _, name := range l.Types {
			types = append(types, pageType{Name: name, Label: descriptions[name].SingularTitle})
		}
		out = append(out, pageLane{ID: l.ID, Label: l.Label, Sub: l.Sub, Row: l.Row, Types: types})
	}
	return out
}
