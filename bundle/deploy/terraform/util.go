package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/statemgmt/resourcestate"
	"github.com/databricks/cli/libs/log"
)

type (
	ResourceState        = resourcestate.ResourceState
	ExportedResourcesMap = resourcestate.ExportedResourcesMap
)

// Partial representation of the Terraform state file format.
// We are only interested global version and serial numbers,
// plus resource types, names, modes, IDs, and ETags (for dashboards).
type resourcesState struct {
	Version   int             `json:"version"`
	Resources []stateResource `json:"resources"`
}

const SupportedStateVersion = 4

// ManagedResourceMode is the tfstate "mode" of a managed resource; data sources use "data".
const ManagedResourceMode = "managed"

type stateResource struct {
	Type      string                  `json:"type"`
	Name      string                  `json:"name"`
	Mode      string                  `json:"mode"`
	Instances []stateResourceInstance `json:"instances"`
}

type stateResourceInstance struct {
	Attributes stateInstanceAttributes `json:"attributes"`
}

type stateInstanceAttributes struct {
	ID string `json:"id"`

	// Some resources such as Apps do not have an ID, so we use the name instead.
	// We need this for cases when such resource is removed from bundle config but
	// exists in the workspace still so we can correctly display its summary.
	Name string `json:"name,omitempty"`
	ETag string `json:"etag,omitempty"`
}

// Returns a mapping resourceKey -> stateInstanceAttributes
// ParseResourcesStateFromBytes parses a terraform state file from already-read bytes.
func ParseResourcesStateFromBytes(ctx context.Context, raw []byte) (ExportedResourcesMap, error) {
	var state resourcesState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	return resourcesStateToMap(ctx, &state)
}

func parseResourcesState(ctx context.Context, path string) (ExportedResourcesMap, error) {
	rawState, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return ParseResourcesStateFromBytes(ctx, rawState)
}

func resourcesStateToMap(ctx context.Context, state *resourcesState) (ExportedResourcesMap, error) {
	if state.Version != SupportedStateVersion {
		return nil, fmt.Errorf("unsupported deployment state version: %d. Try re-deploying the bundle", state.Version)
	}

	result := make(ExportedResourcesMap)

	for _, resource := range state.Resources {
		if resource.Mode != ManagedResourceMode {
			continue
		}
		for _, instance := range resource.Instances {
			var resourceKey string
			var resourceState ResourceState

			groupName, ok := TerraformToGroupName[resource.Type]
			if !ok {
				log.Warnf(ctx, "Unknown Terraform resource type: %s", resource.Type)
				continue
			}

			switch groupName {
			case "secret_acls":
				// Secret ACLs don't have their own state entries; permissions are
				// created alongside the scope in the "secret_scopes" case below.
				continue
			case "secret_scopes":
				resourceKey = "resources." + groupName + "." + resource.Name
				resourceState = ResourceState{ID: instance.Attributes.Name}
				// The direct engine manages permissions as a sub-resource. Migration drops it
				// for scopes without permissions in the config (migrate.DropSecretScopeAclsNotInConfig).
				result[resourceKey+".permissions"] = ResourceState{ID: instance.Attributes.Name}
			case "apps", "database_instances", "database_catalogs", "synced_database_tables", "postgres_projects", "postgres_branches", "postgres_catalogs", "postgres_databases", "postgres_endpoints", "postgres_roles", "postgres_synced_tables":
				resourceKey = "resources." + groupName + "." + resource.Name
				resourceState = ResourceState{ID: instance.Attributes.Name}
			case "dashboards":
				resourceKey = "resources." + groupName + "." + resource.Name
				resourceState = ResourceState{ID: instance.Attributes.ID, ETag: instance.Attributes.ETag}
			case "permissions":
				resourceKey = convertPermissionsResourceNameToKey(resource.Name)
				resourceState = ResourceState{ID: instance.Attributes.ID}
			case "grants":
				resourceKey = convertGrantsResourceNameToKey(resource.Name)
				resourceState = ResourceState{ID: instance.Attributes.ID}
			default:
				resourceKey = "resources." + groupName + "." + resource.Name
				resourceState = ResourceState{ID: instance.Attributes.ID}
			}

			if resourceKey == "" {
				return nil, fmt.Errorf("cannot calculate resource key for type=%q name=%q id=%q", resource.Type, resource.Name, instance.Attributes.ID)
			}

			result[resourceKey] = resourceState
		}
	}

	return result, nil
}

// Returns a mapping resourceKey -> stateInstanceAttributes
func ParseResourcesState(ctx context.Context, b *bundle.Bundle) (ExportedResourcesMap, error) {
	cacheDir, err := Dir(ctx, b)
	if err != nil {
		return nil, err
	}
	filename, _ := b.StateFilenameTerraform(ctx)
	return ParseResourcesStateFromPath(ctx, filepath.Join(cacheDir, filename))
}

// ParseResourcesStateFromPath parses a terraform state file at a known path.
func ParseResourcesStateFromPath(ctx context.Context, path string) (ExportedResourcesMap, error) {
	return parseResourcesState(ctx, path)
}
