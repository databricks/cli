package workspaceurls

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

type postgresURLResource struct {
	namePattern string
	tab         string
}

var postgresURLResources = map[string]postgresURLResource{
	"postgres_projects": {
		namePattern: "projects/{project_id}",
	},
	"postgres_branches": {
		namePattern: "projects/{project_id}/branches/{branch_id}",
	},
	"postgres_endpoints": {
		namePattern: "projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}",
		tab:         "computes",
	},
	"postgres_roles": {
		namePattern: "projects/{project_id}/branches/{branch_id}/roles/{role_id}",
		tab:         "roles-and-databases",
	},
	"postgres_databases": {
		namePattern: "projects/{project_id}/branches/{branch_id}/databases/{database_id}",
		tab:         "roles-and-databases",
	},
	"postgres_snapshot_schedules": {
		namePattern: "projects/{project_id}/branches/{branch_id}/snapshot-schedule",
		tab:         "restore",
	},
	"postgres_snapshots": {
		namePattern: "projects/{project_id}/snapshots/{snapshot_id}",
		tab:         "restore",
	},
}

type resolvedUID struct {
	uid string
	// deleted is set for a soft-deleted branch, which GetBranch still returns until it is purged.
	deleted bool
	err     error
}

// Resolver caches successful and failed Postgres ancestor UID lookups for one
// command. It is not safe for concurrent use.
type Resolver struct {
	postgres postgres.PostgresInterface
	projects map[string]resolvedUID
	branches map[string]resolvedUID
}

// NewResolver creates a command-scoped resolver. The API may be nil only when
// resolving resource types that do not need Postgres metadata.
func NewResolver(api postgres.PostgresInterface) *Resolver {
	return &Resolver{
		postgres: api,
		projects: make(map[string]resolvedUID),
		branches: make(map[string]resolvedUID),
	}
}

// RecordProjectUID caches a project UID already known from deployment state, so
// resolving the project or any of its children does not read the project again.
func (resolver *Resolver) RecordProjectUID(name, uid string) {
	if uid == "" {
		return
	}
	resolver.projects[name] = resolvedUID{uid: uid}
}

// ResourceURL resolves a workspace URL, reading project/branch UIDs and snapshot
// metadata from Postgres when needed. Other resource types use the pure formatter.
func (resolver *Resolver) ResourceURL(ctx context.Context, baseURL url.URL, resourceType, id string) (string, error) {
	resourceType = resolveAlias(resourceType)
	resource, ok := postgresURLResources[resourceType]
	if !ok {
		if result := ResourceURL(baseURL, resourceType, id); result != "" {
			return result, nil
		}
		return "", fmt.Errorf("unknown resource type %q, must be one of: %s", resourceType, strings.Join(ResourceTypes(), ", "))
	}

	projectName, branchName, err := postgresResourceNames(resource, id)
	if err != nil {
		return "", err
	}
	projectUID, err := resolver.projectUID(ctx, projectName)
	if err != nil {
		return "", err
	}
	baseURL.Path = ""
	baseURL.RawPath = ""
	baseURL.Fragment = ""
	baseURL.RawFragment = ""
	projectURL := baseURL.JoinPath("lakebase", "projects", url.PathEscape(projectUID))

	if resourceType == "postgres_snapshots" {
		snapshot, err := resolver.postgres.GetSnapshot(ctx, postgres.GetSnapshotRequest{Name: id})
		if err != nil {
			return "", fmt.Errorf("get snapshot %q for its workspace URL: %w", id, err)
		}
		if snapshot.Status == nil || snapshot.Status.SourceBranch == "" {
			return "", fmt.Errorf("snapshot %q has no source branch; cannot determine its workspace URL", id)
		}
		sourceProject, sourceBranch, err := postgresResourceNames(postgresURLResources["postgres_branches"], snapshot.Status.SourceBranch)
		if err != nil {
			return "", err
		}
		if sourceProject != projectName {
			return "", fmt.Errorf("snapshot %q source branch %q belongs to a different project", id, sourceBranch)
		}
		branchName = sourceBranch
	}

	if branchName == "" {
		return projectURL.String(), nil
	}
	branch := resolver.branch(ctx, branchName)
	if resourceType == "postgres_snapshots" && (branch.deleted || apierr.IsMissing(branch.err)) {
		return projectURL.String(), nil
	}
	if branch.err != nil {
		return "", branch.err
	}
	branchURL := projectURL.JoinPath("branches", url.PathEscape(branch.uid))
	if resource.tab != "" {
		branchURL = branchURL.JoinPath(resource.tab)
	}
	return branchURL.String(), nil
}

func postgresResourceNames(resource postgresURLResource, name string) (string, string, error) {
	parts := strings.Split(name, "/")
	pattern := strings.Split(resource.namePattern, "/")
	valid := len(parts) == len(pattern)
	if valid {
		for index, part := range parts {
			if part == "" || part == "." || part == ".." || (!strings.HasPrefix(pattern[index], "{") && part != pattern[index]) {
				valid = false
				break
			}
		}
	}
	if !valid {
		return "", "", fmt.Errorf("invalid Postgres resource name %q; expected %s", name, resource.namePattern)
	}
	projectName := strings.Join(parts[:2], "/")
	if len(parts) >= 4 && parts[2] == "branches" {
		return projectName, strings.Join(parts[:4], "/"), nil
	}
	return projectName, "", nil
}

func (resolver *Resolver) projectUID(ctx context.Context, name string) (string, error) {
	if result, ok := resolver.projects[name]; ok {
		return result.uid, result.err
	}
	project, err := resolver.postgres.GetProject(ctx, postgres.GetProjectRequest{Name: name})
	result := resolvedUID{}
	if err != nil {
		result.err = fmt.Errorf("resolve project UID for %q: %w", name, err)
	} else if project.Uid == "" {
		result.err = fmt.Errorf("project %q has no UID; cannot determine its workspace URL", name)
	} else {
		result.uid = project.Uid
	}
	resolver.projects[name] = result
	return result.uid, result.err
}

func (resolver *Resolver) branch(ctx context.Context, name string) resolvedUID {
	if result, ok := resolver.branches[name]; ok {
		return result
	}
	branch, err := resolver.postgres.GetBranch(ctx, postgres.GetBranchRequest{Name: name})
	result := resolvedUID{}
	if err != nil {
		result.err = fmt.Errorf("resolve branch UID for %q: %w", name, err)
	} else if branch.Uid == "" {
		result.err = fmt.Errorf("branch %q has no UID; cannot determine its workspace URL", name)
	} else {
		result.uid = branch.Uid
		result.deleted = branch.Status != nil && branch.Status.DeleteTime != nil
	}
	resolver.branches[name] = result
	return result
}
