package permissions

var (
	// AllowedLevels are the levels a top-level permission may have.
	AllowedLevels = []string{CAN_MANAGE, CAN_VIEW, CAN_RUN}
	// ResourceLevels maps each level of a top-level permission to the level it gives on each resource
	// type that takes the top-level permissions, by the type's configuration name.
	ResourceLevels = map[string](map[string]string){
		"jobs": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_VIEW",
			CAN_RUN:    "CAN_MANAGE_RUN",
		},
		"pipelines": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_VIEW",
			CAN_RUN:    "CAN_RUN",
		},
		"experiments": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_READ",
		},
		"models": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_READ",
		},
		"model_serving_endpoints": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_VIEW",
			CAN_RUN:    "CAN_QUERY",
		},
		"dashboards": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_READ",
		},
		"genie_spaces": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_READ",
		},
		"genie_agents": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_READ",
		},
		"zero_ops_agents": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_VIEW",
		},
		"apps": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_USE",
		},
		"secret_scopes": {
			CAN_MANAGE: "MANAGE",
			CAN_VIEW:   "READ",
		},
		"alerts": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_READ",
			CAN_RUN:    "CAN_RUN",
		},
		"sql_warehouses": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_VIEW",
			CAN_RUN:    "CAN_MONITOR",
		},
		"database_instances": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_USE",
		},
		"postgres_projects": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_USE",
		},
		"clusters": {
			// https://docs.databricks.com/aws/en/security/auth/access-control/#compute-acls
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_ATTACH_TO",
			CAN_RUN:    "CAN_RESTART",
		},
		"vector_search_endpoints": {
			// https://docs.databricks.com/aws/en/security/auth/access-control/#vector-search-endpoint-acls
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_USE",
		},
		"instance_pools": {
			CAN_MANAGE: "CAN_MANAGE",
			CAN_VIEW:   "CAN_ATTACH_TO",
		},
	}
)
