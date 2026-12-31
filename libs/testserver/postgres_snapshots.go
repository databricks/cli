package testserver

import (
	"encoding/json"
	"strings"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

func createPostgresSnapshot(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	parent := strings.TrimSuffix(postgresName(req), "/snapshots")
	if _, ok := s.PostgresProjects[parent]; !ok {
		return postgresNotFoundResponse(req.Workspace, "project")
	}
	var input postgres.Snapshot
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	id := req.URL.Query().Get("snapshot_id")
	spec := input.Spec
	if id == "" || spec == nil || spec.SourceBranch == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Snapshot ID and source branch are required")
	}
	branch, ok := s.PostgresBranches[spec.SourceBranch]
	if !ok || branch.Parent != parent {
		return postgresNotFoundResponse(req.Workspace, "branch")
	}
	name := parent + "/snapshots/" + id
	if _, ok := s.PostgresSnapshots[name]; ok {
		return apiError(409, "ALREADY_EXISTS", "Snapshot already exists")
	}

	now := nowTime(req.Workspace)
	if spec.Ttl != nil {
		if spec.ExpireTime != nil || spec.Ttl.AsDuration() <= 0 {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"TTL must be positive and cannot be combined with expire_time")
		}
		spec.ExpireTime = sdktime.New(now.AsTime().Add(spec.Ttl.AsDuration()))
		spec.Ttl = nil
	}
	if spec.NoExpiry == (spec.ExpireTime != nil) {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Set exactly one of no_expiry, ttl or expire_time")
	}
	if spec.ExpireTime != nil && !spec.ExpireTime.AsTime().After(now.AsTime()) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Expiration must be in the future")
	}

	snapshot := postgres.Snapshot{
		Name:       name,
		SnapshotId: id,
		Uid:        req.Workspace.nextUUID(),
		CreateTime: now,
		Spec:       spec,
		Status: &postgres.SnapshotStatus{
			SourceBranch: spec.SourceBranch,
			ExpireTime:   spec.ExpireTime,
			NoExpiry:     spec.NoExpiry,
		},
	}
	s.PostgresSnapshots[name] = snapshot
	return s.createTypedOperationLocked(parent, "Snapshot", snapshot)
}

func listPostgresSnapshots(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	parent := strings.TrimSuffix(postgresName(req), "/snapshots")
	if _, ok := s.PostgresProjects[parent]; !ok {
		return postgresNotFoundResponse(req.Workspace, "project")
	}
	items := listChildren(s.PostgresSnapshots, parent+"/snapshots/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return postgres.ListSnapshotsResponse{Snapshots: page, NextPageToken: token}
}
