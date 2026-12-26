package testserver

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/postgres"
)

func createPostgresCdfConfig(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	parent := strings.TrimSuffix(postgresName(req), "/cdf-configs")
	if _, ok := s.PostgresDatabases[parent]; !ok {
		return postgresNotFoundResponse(req.Workspace, "database")
	}

	var config postgres.CdfConfig
	if err := json.Unmarshal(req.Body, &config); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if config.Catalog == "" || config.Schema == "" || config.PostgresSchema == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Catalog, schema and Postgres schema are required")
	}
	config.CdfConfigId = cmp.Or(req.URL.Query().Get("cdf_config_id"), config.PostgresSchema)
	config.Name = parent + "/cdf-configs/" + config.CdfConfigId
	for _, other := range listChildren(s.PostgresCdfConfigs, parent+"/cdf-configs/") {
		if other.Name == config.Name || other.PostgresSchema == config.PostgresSchema {
			return apiError(409, "ALREADY_EXISTS",
				"CDF config with this ID or Postgres schema already exists")
		}
	}
	config.CreateTime = nowTime(req.Workspace)
	s.PostgresCdfConfigs[config.Name] = config
	return s.createTypedOperationLocked(parent, "CdfConfig", config)
}

func listPostgresCdfConfigs(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	parent := strings.TrimSuffix(postgresName(req), "/cdf-configs")
	if _, ok := s.PostgresDatabases[parent]; !ok {
		return postgresNotFoundResponse(req.Workspace, "database")
	}
	items := listChildren(s.PostgresCdfConfigs, parent+"/cdf-configs/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return postgres.ListCdfConfigsResponse{CdfConfigs: page, NextPageToken: token}
}

// The fake has no Postgres SQL engine. Synced tables in a Lakebase catalog
// supply the source tables, and the CDF config supplies their UC destination.
func (s *FakeWorkspace) postgresCdfStatusesLocked(
	config postgres.CdfConfig,
) map[string]postgres.CdfStatus {
	parent, _, _ := strings.Cut(config.Name, "/cdf-configs/")
	db := s.PostgresDatabases[parent]
	statuses := make(map[string]postgres.CdfStatus)
	for name := range s.PostgresSyncedTables {
		parts := strings.Split(strings.TrimPrefix(name, "synced_tables/"), ".")
		if len(parts) != 3 || parts[1] != config.PostgresSchema {
			continue
		}
		catalog, ok := s.PostgresCatalogs["catalogs/"+parts[0]]
		if !ok || catalog.Status.Branch != db.Parent ||
			catalog.Status.PostgresDatabase != db.Status.PostgresDatabase {
			continue
		}
		table := parts[2]
		statuses[table] = postgres.CdfStatus{
			Name:          config.Name + "/cdf-statuses/" + table,
			PostgresTable: table,
			UcTable:       config.Catalog + "." + config.Schema + "." + table,
			State:         postgres.CdfStateCdfStateStreaming,
			CreateTime:    config.CreateTime,
		}
	}
	return statuses
}

func getPostgresCdfStatus(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	parent, table, _ := strings.Cut(postgresName(req), "/cdf-statuses/")
	config, ok := s.PostgresCdfConfigs[parent]
	if !ok {
		return postgresNotFoundResponse(req.Workspace, "CDF config")
	}
	status, ok := s.postgresCdfStatusesLocked(config)[table]
	if !ok {
		return postgresNotFoundResponse(req.Workspace, "CDF status")
	}
	return status
}

func listPostgresCdfStatuses(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	parent := strings.TrimSuffix(postgresName(req), "/cdf-statuses")
	config, ok := s.PostgresCdfConfigs[parent]
	if !ok {
		return postgresNotFoundResponse(req.Workspace, "CDF config")
	}
	items := listChildren(s.postgresCdfStatusesLocked(config), "")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return postgres.ListCdfStatusesResponse{CdfStatuses: page, NextPageToken: token}
}
