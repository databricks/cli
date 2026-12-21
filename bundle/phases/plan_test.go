package phases

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelineDeletionCascades(t *testing.T) {
	// The value must be read from persisted state (what the delete uses), not config.
	b := &bundle.Bundle{}
	data := dstate.NewDatabase("lineage", 1)
	data.State["resources.pipelines.cascade_true"] = dstate.ResourceEntry{ID: "1", State: json.RawMessage(`{"cascade_on_destroy": true}`)}
	data.State["resources.pipelines.cascade_false"] = dstate.ResourceEntry{ID: "2", State: json.RawMessage(`{"cascade_on_destroy": false}`)}
	data.State["resources.pipelines.cascade_unset"] = dstate.ResourceEntry{ID: "3", State: json.RawMessage(`{}`)}
	data.State["resources.pipelines.cascade_empty"] = dstate.ResourceEntry{ID: "4"}
	b.DeploymentBundle.StateDB.OpenWithData(filepath.Join(t.TempDir(), "resources.json"), data)

	tests := []struct {
		name        string
		bundle      *bundle.Bundle
		resourceKey string
		want        bool
	}{
		{
			name:        "cascade_on_destroy explicitly true",
			bundle:      b,
			resourceKey: "resources.pipelines.cascade_true",
			want:        true,
		},
		{
			name:        "cascade_on_destroy explicitly false",
			bundle:      b,
			resourceKey: "resources.pipelines.cascade_false",
			want:        false,
		},
		{
			name:        "cascade_on_destroy unset defaults to cascade",
			bundle:      b,
			resourceKey: "resources.pipelines.cascade_unset",
			want:        true,
		},
		{
			name:        "empty persisted state defaults to cascade",
			bundle:      b,
			resourceKey: "resources.pipelines.cascade_empty",
			want:        true,
		},
		{
			name:        "missing state entry defaults to cascade",
			bundle:      b,
			resourceKey: "resources.pipelines.does_not_exist",
			want:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action := deployplan.Action{
				ResourceKey: tt.resourceKey,
				ActionType:  deployplan.Delete,
			}
			cascade, err := pipelineDeletionCascades(tt.bundle, action)
			require.NoError(t, err)
			assert.Equal(t, tt.want, cascade)
		})
	}
}

// addResource adds an empty resource of the given type to the configuration, with
// lifecycle.prevent_destroy set when asked. It goes by the Go fields because the
// lifecycle of some types is not a field of the configuration files.
func addResource(t *testing.T, b *bundle.Bundle, resourceType, name string, preventDestroy bool) {
	groups := reflect.ValueOf(&b.Config.Resources).Elem()
	for i := range groups.NumField() {
		if tag, _, _ := strings.Cut(groups.Type().Field(i).Tag.Get("json"), ","); tag != resourceType {
			continue
		}
		group := groups.Field(i)
		if group.IsNil() {
			group.Set(reflect.MakeMap(group.Type()))
		}
		resource := reflect.New(group.Type().Elem().Elem())
		group.SetMapIndex(reflect.ValueOf(name), resource)
		if !preventDestroy {
			return
		}
		lifecycle := resource.Elem().FieldByName("Lifecycle")
		if lifecycle.Kind() == reflect.Pointer {
			lifecycle.Set(reflect.New(lifecycle.Type().Elem()))
			lifecycle = lifecycle.Elem()
		}
		lifecycle.FieldByName("PreventDestroy").SetBool(true)
		return
	}
	require.Fail(t, "no such resource type", resourceType)
}

func TestCheckPreventDestroyForAllResources(t *testing.T) {
	for resourceType := range config.SupportedResources() {
		t.Run(resourceType, func(t *testing.T) {
			b := &bundle.Bundle{}
			addResource(t, b, resourceType, "test_resource", true)

			actions := []deployplan.Action{
				{
					ResourceKey: "resources." + resourceType + ".test_resource",
					ActionType:  deployplan.Recreate,
				},
			}

			err := checkForPreventDestroy(b, actions)
			require.Error(t, err)
			require.Contains(t, err.Error(), "resources."+resourceType+".test_resource has lifecycle.prevent_destroy set")
			require.Contains(t, err.Error(), "but the plan calls for this resource to be recreated or destroyed")
			require.Contains(t, err.Error(), "disable lifecycle.prevent_destroy for resources."+resourceType+".test_resource")
		})
	}
}

func TestCheckPreventDestroyForJob(t *testing.T) {
	b := &bundle.Bundle{}
	addResource(t, b, "jobs", "test_resource", true)

	actions := []deployplan.Action{
		{
			ResourceKey: "resources.jobs.test_resource",
			ActionType:  deployplan.Recreate,
		},
	}

	err := checkForPreventDestroy(b, actions)
	require.Error(t, err)
	require.Contains(t, err.Error(), "resources.jobs.test_resource has lifecycle.prevent_destroy set")
	require.Contains(t, err.Error(), "but the plan calls for this resource to be recreated or destroyed")
	require.Contains(t, err.Error(), "disable lifecycle.prevent_destroy for resources.jobs.test_resource")
}

func TestCheckPreventDestroyForApp(t *testing.T) {
	b := &bundle.Bundle{}
	addResource(t, b, "apps", "test_resource", true)

	actions := []deployplan.Action{
		{
			ResourceKey: "resources.apps.test_resource",
			ActionType:  deployplan.Delete,
		},
	}

	err := checkForPreventDestroy(b, actions)
	require.Error(t, err)
	require.Contains(t, err.Error(), "resources.apps.test_resource has lifecycle.prevent_destroy set")
}

func TestCheckPreventDestroyNoError(t *testing.T) {
	b := &bundle.Bundle{}
	addResource(t, b, "jobs", "test_resource", false)

	actions := []deployplan.Action{
		{
			ResourceKey: "resources.jobs.test_resource",
			ActionType:  deployplan.Recreate,
		},
	}

	err := checkForPreventDestroy(b, actions)
	require.NoError(t, err)
}

func TestCheckForPreventDestroyWhenFirstHasNoPreventDestroy(t *testing.T) {
	b := &bundle.Bundle{}
	addResource(t, b, "jobs", "test_job", false)
	addResource(t, b, "apps", "test_app", true)

	actions := []deployplan.Action{
		{
			ResourceKey: "resources.jobs.test_job",
			ActionType:  deployplan.Recreate,
		},
		{
			ResourceKey: "resources.apps.test_app",
			ActionType:  deployplan.Recreate,
		},
	}

	err := checkForPreventDestroy(b, actions)
	require.Error(t, err)
	require.Contains(t, err.Error(), "resources.apps.test_app has lifecycle.prevent_destroy set")
}

// A key that cannot be read must stop the check: skipping it would let the resource
// be destroyed unchecked.
func TestCheckPreventDestroyUnparsableKey(t *testing.T) {
	b := &bundle.Bundle{}
	addResource(t, b, "jobs", "test_resource", true)

	err := checkForPreventDestroy(b, []deployplan.Action{
		{ResourceKey: "resources.jobs.test_resource[", ActionType: deployplan.Delete},
	})
	require.EqualError(t, err, `failed to parse "resources.jobs.test_resource["`)

	// The permissions and the grants of a resource have no lifecycle.
	err = checkForPreventDestroy(b, []deployplan.Action{
		{ResourceKey: "resources.jobs.test_resource.permissions", ActionType: deployplan.Delete},
	})
	require.NoError(t, err)
}
