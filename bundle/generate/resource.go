package generate

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/databricks/databricks-sdk-go"
)

func ReadResource(ctx context.Context, client *databricks.WorkspaceClient, group, id string, preserveExisting bool) (dyn.Value, string, error) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources[group], group, client)
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	remote, err := adapter.DoRead(ctx, id)
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	state, err := adapter.RemapState(remote)
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	state = generationState(state, remote)
	value, name, err := resourceToValue(group, adapter, state)
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	value, err = AddResourceAccessControl(ctx, client, group, id, remote, value, preserveExisting)
	return value, generationResourceName(group, id, name), err
}

func generationResourceName(group, id, name string) string {
	if name != "" {
		return name
	}
	switch group {
	case "postgres_branches", "postgres_databases", "postgres_endpoints", "postgres_roles", "postgres_data_apis", "postgres_snapshot_schedules":
		return id
	}
	return name
}

func resourceToValue(group string, adapter *dresources.Adapter, state any) (dyn.Value, string, error) {
	if scope, ok := state.(*dresources.SecretScopeConfig); ok {
		state = &resources.SecretScope{
			Name:             scope.Scope,
			BackendType:      scope.ScopeBackendType,
			KeyvaultMetadata: scope.BackendAzureKeyvault,
		}
	}
	value, err := convert.FromTyped(state, dyn.NilValue)
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	value, err = EscapeResourceValue(value)
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	resource := reflect.New(config.ResourcesTypes()[group]).Interface().(config.ConfigResource)
	err = convert.ToTyped(resource, value)
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	value, err = convert.FromTyped(resource, dyn.NilValue)
	if err != nil {
		return dyn.InvalidValue, "", err
	}

	var excluded []*structpath.PatternNode
	err = structwalk.WalkType(reflect.TypeOf(resource), func(path *structpath.PatternNode, _ reflect.Type, field *reflect.StructField) bool {
		if field != nil && (field.Tag.Get("bundle") == "readonly" || field.Tag.Get("bundle") == "internal") {
			excluded = append(excluded, path)
			return false
		}
		return true
	})
	if err != nil {
		return dyn.InvalidValue, "", err
	}
	for _, lifecycle := range []*dresources.ResourceLifecycleConfig{adapter.ResourceConfig(), adapter.GeneratedResourceConfig()} {
		for _, rule := range slices.Concat(lifecycle.IgnoreRemoteChanges, lifecycle.IgnoreLocalChanges) {
			if rule.Reason == "output_only" || rule.Reason == "spec:output_only" {
				excluded = append(excluded, rule.Field)
			}
		}
	}
	value, err = dyn.Walk(value, func(path dyn.Path, value dyn.Value) (dyn.Value, error) {
		if value.Kind() == dyn.KindNil {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		structPath := dyn.ToStructPath(path)
		if adapter.IsInternalIDField(structPath) {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		if slices.ContainsFunc(excluded, structPath.HasPatternPrefix) {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		return value, nil
	})
	return value, dynvar.Unescape(resource.GetName()), err
}

func EscapeResourceValue(value dyn.Value) (dyn.Value, error) {
	return dyn.Walk(value, func(_ dyn.Path, value dyn.Value) (dyn.Value, error) {
		if text, ok := value.AsString(); ok {
			return dyn.NewValue(strings.ReplaceAll(text, "${", "$${"), value.Locations()), nil
		}
		return value, nil
	})
}
