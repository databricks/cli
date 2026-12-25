package testserver

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/postgres"
)

func createPostgresMigration(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	var input postgres.Migration
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	id := req.URL.Query().Get("migration_id")
	if id == "" || input.SourceConnection == "" || input.MigrationType == "" ||
		len(input.DatabaseMappings) == 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Migration ID, source connection, type and database mappings are required")
	}
	name := "migrations/" + id
	if _, ok := s.PostgresMigrations[name]; ok {
		return apiError(409, "ALREADY_EXISTS", "Migration already exists")
	}
	for i := range input.DatabaseMappings {
		m := &input.DatabaseMappings[i]
		if m.SourceDatabase == "" {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Missing source database")
		}
		m.EffectiveTargetDatabase = cmp.Or(m.TargetDatabase, m.SourceDatabase)
	}
	now := nowTime(req.Workspace)
	migration := postgres.Migration{
		Name:             name,
		SourceConnection: input.SourceConnection,
		MigrationType:    input.MigrationType,
		DatabaseMappings: input.DatabaseMappings,
		TargetBranch:     input.TargetBranch,
		CreateTime:       now,
		UpdateTime:       now,
		State:            postgres.MigrationStateMigrationStateDraft,
	}
	s.PostgresMigrations[name] = migration
	return s.createOperationLocked(name, migration)
}

func listPostgresMigrations(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	items := listChildren(s.PostgresMigrations, "migrations/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return postgres.ListMigrationsResponse{Migrations: page, NextPageToken: token}
}

func assessPostgresMigration(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := strings.TrimSuffix(postgresName(req), "/assess")
	migration, ok := s.PostgresMigrations[name]
	if !ok {
		return postgresNotFoundResponse(req.Workspace, "migration")
	}

	now := nowTime(req.Workspace)
	assessment := postgres.Assessment{
		Name:         name + "/assessments/" + req.Workspace.nextUUID(),
		CreateTime:   now,
		CompleteTime: now,
		State:        postgres.AssessmentStateAssessmentStateReady,
	}
	for _, mapping := range migration.DatabaseMappings {
		assessment.Checks = append(assessment.Checks, postgres.AssessmentCheck{
			CheckId:         "database-size",
			Database:        mapping.SourceDatabase,
			Verdict:         postgres.AssessmentCheckVerdictAssessmentCheckVerdictPass,
			ForceSendFields: []string{"BlocksMigration"},
		})
	}
	s.PostgresAssessments[assessment.Name] = assessment
	migration.State = postgres.MigrationStateMigrationStateReadyToStart
	migration.UpdateTime = now
	s.PostgresMigrations[name] = migration
	return s.createOperationLocked(name, postgres.AssessMigrationResponse{
		Assessment: &assessment,
	})
}

func listPostgresAssessments(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	parent := strings.TrimSuffix(postgresName(req), "/assessments")
	if _, ok := s.PostgresMigrations[parent]; !ok {
		return postgresNotFoundResponse(req.Workspace, "migration")
	}
	items := listChildren(s.PostgresAssessments, parent+"/assessments/")
	slices.SortFunc(items, func(a, b postgres.Assessment) int {
		return b.CreateTime.AsTime().Compare(a.CreateTime.AsTime())
	})
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return postgres.ListAssessmentsResponse{Assessments: page, NextPageToken: token}
}
