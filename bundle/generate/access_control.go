package generate

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

func PrepareResourceValue(ctx context.Context, client *databricks.WorkspaceClient, group, id string, remote any, value dyn.Value, preserveExisting bool) (dyn.Value, error) {
	value, err := EscapeResourceValue(value)
	if err != nil {
		return dyn.InvalidValue, err
	}
	return AddResourceAccessControl(ctx, client, group, id, remote, value, preserveExisting)
}

func AddResourceAccessControl(ctx context.Context, client *databricks.WorkspaceClient, group, id string, remote any, value dyn.Value, preserveExisting bool) (dyn.Value, error) {
	for _, field := range []string{"permissions", "grants"} {
		subgroup := group + "." + field
		implementation, ok := dresources.SupportedResources[subgroup]
		if !ok {
			continue
		}
		adapter, err := dresources.NewAdapter(implementation, subgroup, client)
		if err != nil {
			return dyn.InvalidValue, err
		}
		node := "resources." + group + ".generated"
		input := reflect.New(config.ResourcesTypes()[subgroup]).Interface()
		state, err := adapter.PrepareInputConfig(input, node+"."+field)
		if err != nil {
			return dyn.InvalidValue, err
		}
		err = resolveAccessControlReferences(state, node, id, remote)
		if err != nil {
			return dyn.InvalidValue, err
		}
		subID, err := accessControlID(state.Value)
		if err != nil {
			return dyn.InvalidValue, err
		}
		access, err := adapter.DoRead(ctx, subID)
		if err != nil {
			if !preserveExisting && errors.Is(err, apierr.ErrPermissionDenied) {
				logdiag.LogDiag(ctx, diag.Warningf("Omitting %s because access was denied. Obtain permission to read the access controls, or use --preserve-existing to require a complete export.", subgroup)[0])
				continue
			}
			return dyn.InvalidValue, fmt.Errorf("reading %s: %w", subgroup, err)
		}
		var entries any
		switch access := access.(type) {
		case *dresources.PermissionsState:
			entries = access.EmbeddedSlice
		case *dresources.GrantsState:
			entries = access.EmbeddedSlice
		case *dresources.SecretScopeAclsState:
			entries, err = secretScopePermissions(ctx, client, access.Acls)
			if err != nil {
				return dyn.InvalidValue, err
			}
		default:
			return dyn.InvalidValue, fmt.Errorf("unexpected access control state %T", access)
		}
		accessValue, err := convert.FromTyped(entries, dyn.NilValue)
		if err != nil {
			return dyn.InvalidValue, err
		}
		if accessValue.Kind() == dyn.KindNil || len(accessValue.MustSequence()) == 0 {
			continue
		}
		accessValue, err = EscapeResourceValue(accessValue)
		if err != nil {
			return dyn.InvalidValue, err
		}
		value, err = dyn.Set(value, field, accessValue)
		if err != nil {
			return dyn.InvalidValue, err
		}
	}
	return value, nil
}

func resolveAccessControlReferences(state *structvar.StructVar, node, id string, remote any) error {
	templates := make([]string, 0, len(state.Refs))
	for _, template := range state.Refs {
		templates = append(templates, template)
	}
	slices.Sort(templates)
	for _, template := range templates {
		reference, _ := dynvar.NewRef(dyn.V(template))
		for _, path := range reference.References() {
			field, ok := strings.CutPrefix(path, node+".")
			if !ok {
				return fmt.Errorf("unexpected access control reference %q", path)
			}
			var value any = id
			if field != "id" {
				fieldPath, err := structpath.ParsePath(field)
				if err != nil {
					return err
				}
				value, err = structaccess.Get(remote, fieldPath)
				if err != nil {
					return err
				}
			}
			if err := state.ResolveRef("${"+path+"}", value); err != nil {
				return err
			}
		}
	}
	return nil
}

func accessControlID(state any) (string, error) {
	switch state := state.(type) {
	case *dresources.PermissionsState:
		return state.ObjectID, nil
	case *dresources.GrantsState:
		return state.SecurableType + "/" + state.FullName, nil
	case *dresources.SecretScopeAclsState:
		return state.ScopeName, nil
	default:
		return "", fmt.Errorf("unexpected access control state %T", state)
	}
}

func secretScopePermissions(ctx context.Context, client *databricks.WorkspaceClient, acls []workspace.AclItem) ([]resources.SecretScopePermission, error) {
	var permissions []resources.SecretScopePermission
	for _, acl := range acls {
		groups, err := client.GroupsV2.ListAll(ctx, iam.ListGroupsRequest{Filter: fmt.Sprintf("displayName eq %q", acl.Principal)})
		if err != nil {
			return nil, fmt.Errorf("identifying secret scope principal %q: %w", acl.Principal, err)
		}
		permission := resources.SecretScopePermission{Level: resources.SecretScopePermissionLevel(acl.Permission)}
		switch {
		case slices.ContainsFunc(groups, func(group iam.Group) bool { return group.DisplayName == acl.Principal }):
			permission.GroupName = acl.Principal
		case iamutil.IsServicePrincipalName(acl.Principal):
			permission.ServicePrincipalName = acl.Principal
		default:
			permission.UserName = acl.Principal
		}
		permissions = append(permissions, permission)
	}
	return permissions, nil
}
