package permissions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/paths"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"golang.org/x/sync/errgroup"
)

type workspaceRootPermissions struct {
	applied *[]resources.Permission
	missing *[]resources.Permission
}

func ApplyWorkspaceRootPermissions() bundle.Mutator {
	return &workspaceRootPermissions{}
}

// ApplyWorkspaceRootPermissionsWithFallback retries a rejected grant with a shorter ACL
// without deleted bundle principals. On success it narrows applied so the caller grants the rest
// after deployment, and reports the principals it found missing in missing, so the caller
// keeps them out of the post-deployment grant.
func ApplyWorkspaceRootPermissionsWithFallback(applied *[]resources.Permission, missing *[]resources.Permission) bundle.Mutator {
	return &workspaceRootPermissions{applied: applied, missing: missing}
}

func (*workspaceRootPermissions) Name() string {
	return "ApplyWorkspaceRootPermissions"
}

// Apply implements bundle.Mutator.
func (m *workspaceRootPermissions) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	workspace := b.Config.Workspace
	if b.IsImmutableFolder() {
		// For immutable bundles, file_path and artifact_path point into content-addressed
		// snapshot storage that is not a normal workspace folder. Clear them so that
		// giveAccessForWorkspaceRoot only applies permissions to root_path (and the
		// state_path / resource_path nested under it), which still need ACLs for
		// shared deployments to work correctly.
		workspace.FilePath = ""
		workspace.ArtifactPath = ""
	}

	declared := b.Config.Permissions
	if m.applied != nil {
		declared = *m.applied
	}
	stateFolderPermissions, err := giveAccessForWorkspaceRoot(ctx, b, workspace, declared)
	if m.applied != nil && b.DeploymentBundle.StateDB.IsOpen() && isRejectedGrant(err) {
		var fallback []resources.Permission
		for _, p := range b.Config.Permissions {
			if path, ok := resources.ServicePrincipalApplicationIDReference(p.ServicePrincipalName); ok {
				// Folder grants use application IDs, but SCIM existence checks need the saved resource ID.
				id := b.DeploymentBundle.StateDB.GetResourceID(path[:3].String())
				if id == "" {
					continue
				}
				exists, lookupErr := new(resources.ServicePrincipal).Exists(ctx, b.WorkspaceClient(ctx), id)
				if lookupErr != nil {
					// Keep the grant error: without the lookup it is unknown which principal is gone.
					return diag.FromErr(err)
				}
				if !exists {
					// The principal is gone but its state entry survives, so a grant
					// resolved from state would send it again. Report it as missing.
					ready, _ := b.DeploymentBundle.ResolveServicePrincipalPermissions([]resources.Permission{p})
					if m.missing != nil && len(ready) == 1 {
						*m.missing = append(*m.missing, ready[0])
					}
					continue
				}
			}
			fallback = append(fallback, p)
		}
		fallback, _ = b.DeploymentBundle.ResolveServicePrincipalPermissions(fallback)
		if len(fallback) < len(declared) {
			stateFolderPermissions, err = giveAccessForWorkspaceRoot(ctx, b, workspace, fallback)
			if err == nil {
				declared = fallback
				*m.applied = fallback
			}
		}
	}
	if err != nil {
		return diag.FromErr(err)
	}

	recordPermissionMetrics(b, stateFolderPermissions, declared)
	return nil
}

// SetWorkspaceRootPermissions applies a resolved ACL after deployment.
func SetWorkspaceRootPermissions(ctx context.Context, b *bundle.Bundle, declared []resources.Permission) error {
	_, err := giveAccessForWorkspaceRoot(ctx, b, b.Config.Workspace, declared)
	return err
}

// WithoutMissingPrincipals removes the grants of the principals that the pre-apply folder
// grant found missing. The fallback left them out of the folder ACL, and unless the
// deployment recreated one under another application ID, it is still missing, so granting
// it again would fail the deploy.
func WithoutMissingPrincipals(perms, missing []resources.Permission) []resources.Permission {
	if len(missing) == 0 {
		return perms
	}
	dropped := make(map[string]bool, len(missing))
	for _, p := range missing {
		if p.ServicePrincipalName != "" {
			dropped[p.ServicePrincipalName] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(perms), func(p resources.Permission) bool {
		return dropped[p.ServicePrincipalName]
	})
}

type folderGrantError struct{ error }

func (e folderGrantError) Unwrap() error { return e.error }

// Only a rejected permissions request may narrow the ACL: a failed folder lookup
// or transient failure could revoke access from principals that still exist.
func isRejectedGrant(err error) bool {
	if _, ok := errors.AsType[folderGrantError](err); !ok {
		return false
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && (apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusNotFound)
}

// giveAccessForWorkspaceRoot applies the bundle's top-level permissions to the
// workspace folders and returns the resulting permissions of the folder that holds
// the deployment state. It returns nil only when no permissions are declared, in
// which case no folders are synced.
func giveAccessForWorkspaceRoot(ctx context.Context, b *bundle.Bundle, wsConfig config.Workspace, declared []resources.Permission) (*WorkspacePathPermissions, error) {
	var permissions []workspace.WorkspaceObjectAccessControlRequest
	for _, p := range declared {
		level, err := GetWorkspaceObjectPermissionLevel(string(p.Level))
		if err != nil {
			return nil, err
		}

		permissions = append(permissions, workspace.WorkspaceObjectAccessControlRequest{
			GroupName:            p.GroupName,
			UserName:             p.UserName,
			ServicePrincipalName: p.ServicePrincipalName,
			PermissionLevel:      level,
		})
	}

	if len(permissions) == 0 {
		return nil, nil
	}

	w := b.WorkspaceClient(ctx).Workspace
	wsPaths := paths.CollectUniqueWorkspacePathPrefixes(wsConfig)

	// Each goroutine writes the folder's resulting permissions into its own slot,
	// so they are inspected after Wait rather than concurrently.
	folderPermissions := make([]*WorkspacePathPermissions, len(wsPaths.Paths))
	g, ctx := errgroup.WithContext(ctx)
	for i, p := range wsPaths.Paths {
		g.Go(func() error {
			wp, err := setPermissions(ctx, w, p, permissions)
			folderPermissions[i] = wp
			return err
		})
	}

	if err := g.Wait(); err != nil {
		return nil, err
	}

	// Return the permissions of the folder governing the deployment state. When
	// state_path is nested under root_path it is deduplicated out of the collected
	// paths, so Governing resolves it to root_path, whose ACL it inherits.
	stateFolder := wsPaths.Governing(wsConfig.StatePath)
	i := slices.Index(wsPaths.Paths, stateFolder)
	if i < 0 {
		return nil, nil
	}
	return folderPermissions[i], nil
}

func setPermissions(ctx context.Context, w workspace.WorkspaceInterface, path string, permissions []workspace.WorkspaceObjectAccessControlRequest) (*WorkspacePathPermissions, error) {
	// Shared folders are writable by all workspace users and the sync does not modify
	// them. Return that ACL statically so callers need no special case for them.
	if libraries.IsWorkspaceSharedPath(path) {
		return &WorkspacePathPermissions{
			Path:        path,
			Permissions: []resources.Permission{{Level: CAN_MANAGE, GroupName: "users"}},
		}, nil
	}

	obj, err := w.GetStatusByPath(ctx, path)
	if err != nil {
		return nil, err
	}

	// Reusing the SetPermissions response (the folder's resulting ACL) lets us compare
	// it against the declaration without an extra API call. The Set replaces the direct
	// ACL with the declared permissions, so any principal still showing higher access is
	// inherited from a parent folder.
	resp, err := w.SetPermissions(ctx, workspace.WorkspaceObjectPermissionsRequest{
		WorkspaceObjectId:   strconv.FormatInt(obj.ObjectId, 10),
		WorkspaceObjectType: "directories",
		AccessControlList:   permissions,
	})
	if err != nil {
		return nil, folderGrantError{err}
	}

	return ObjectAclToResourcePermissions(path, resp.AccessControlList), nil
}

func GetWorkspaceObjectPermissionLevel(bundlePermission string) (workspace.WorkspaceObjectPermissionLevel, error) {
	switch bundlePermission {
	case CAN_MANAGE:
		return workspace.WorkspaceObjectPermissionLevelCanManage, nil
	case CAN_RUN:
		return workspace.WorkspaceObjectPermissionLevelCanRun, nil
	case CAN_VIEW:
		return workspace.WorkspaceObjectPermissionLevelCanRead, nil
	default:
		return "", fmt.Errorf("unsupported bundle permission level %s", bundlePermission)
	}
}

// recordPermissionMetrics records telemetry describing how the deployment state
// folder's permissions relate to the bundle's declared permissions. stateFolderPerms
// is the folder's resulting ACL, or nil when no permissions are declared (no folders
// are synced in that case).
//
// Alongside the single auto-migration verdict it emits an independent boolean breakdown
// (state folder location, whether a permissions section is set, and which principal
// types have undeclared write access) so the population can be sliced directly.
func recordPermissionMetrics(b *bundle.Bundle, stateFolderPerms *WorkspacePathPermissions, declared []resources.Permission) {
	statePath := b.Config.Workspace.StatePath
	deployer := deployingUserName(b)

	isShared := libraries.IsWorkspaceSharedPath(statePath)
	owner, underUserHome := userHomeOwner(statePath)

	b.Telemetry.StatePathIsShared = new(isShared)
	b.Telemetry.PermissionsSectionSet = new(len(b.Config.Permissions) > 0)

	// userHomeOwner yields a non-empty owner whenever underUserHome is true, so the two
	// home flags are exact complements: an unresolved deployer ("") never equals the
	// owner and falls into the other-user bucket. StatePathOther covers any /Workspace
	// folder that is neither shared nor a user home.
	b.Telemetry.StatePathInDeployerHome = new(underUserHome && owner == deployer)
	b.Telemetry.StatePathInOtherUserHome = new(underUserHome && owner != deployer)
	b.Telemetry.StatePathOther = new(!isShared && !underUserHome)

	// stateFolderPerms is nil when no permissions are declared, in which case there are
	// no undeclared writers (the migration mirrors the folder's ACLs).
	var undeclared []resources.Permission
	if stateFolderPerms != nil {
		undeclared = stateFolderPerms.UndeclaredWriters(declared)
	}
	self, otherUser, servicePrincipal, group := undeclaredWriterTypes(undeclared, deployer)
	b.Telemetry.DMSUndeclaredDeployingUser = new(self)
	b.Telemetry.DMSUndeclaredOtherUser = new(otherUser)
	b.Telemetry.DMSUndeclaredServicePrincipal = new(servicePrincipal)
	b.Telemetry.DMSUndeclaredGroup = new(group)

	// Set exactly one of the auto-migration verdict flags.
	*autoMigrationVerdict(b, stateFolderPerms, undeclared) = true
}

// autoMigrationVerdict returns the telemetry flag describing whether this deploy is
// compatible with an automatic migration of the deployment state to a dedicated
// state storage service. undeclared is the state folder's undeclared writers (empty
// when no permissions are declared). See bundle.Telemetry.DMSCompatAuto.
func autoMigrationVerdict(b *bundle.Bundle, stateFolderPerms *WorkspacePathPermissions, undeclared []resources.Permission) *bool {
	// No permissions section: the migration mirrors the state folder's ACLs onto the
	// deployment (CAN_EDIT -> CAN_EDIT, CAN_MANAGE -> CAN_MANAGE), preserving
	// everyone's access wherever the state lives.
	if len(b.Config.Permissions) == 0 {
		return &b.Telemetry.DMSCompatAuto
	}

	// A permissions section is set. The state folder is always one of the synced bundle
	// folders (a /Volumes state_path is rejected earlier by ValidateVolumePath), so
	// stateFolderPerms is non-nil here. Guard against nil regardless so a telemetry
	// computation can never panic the deploy.
	if stateFolderPerms == nil {
		return &b.Telemetry.DMSCompatNot
	}

	// The migration applies exactly the declared permissions to the deployment, so
	// anyone with write access to the state folder who is not declared loses the
	// ability to deploy.
	switch {
	case len(undeclared) == 0:
		return &b.Telemetry.DMSCompatAuto
	case len(undeclared) == 1 && isDeployingUser(b, undeclared[0]):
		// The deploying user is the only undeclared writer. The migration grants the
		// deploying user CAN_MANAGE on the deployment object, so this deploy is
		// auto-migratable if we choose to preserve that grant on future deploys.
		return &b.Telemetry.DMSCompatOnlySelfUndeclared
	default:
		return &b.Telemetry.DMSCompatNot
	}
}

// undeclaredWriterTypes classifies undeclared writers by principal type, distinguishing
// the deploying user from other users.
func undeclaredWriterTypes(undeclared []resources.Permission, deployer string) (self, otherUser, servicePrincipal, group bool) {
	for _, p := range undeclared {
		switch {
		case permissionMatchesIdentity(p, deployer):
			self = true
		case p.UserName != "":
			otherUser = true
		case p.ServicePrincipalName != "":
			servicePrincipal = true
		case p.GroupName != "":
			group = true
		}
	}
	return self, otherUser, servicePrincipal, group
}

// userHomeOwner returns the owner of the user home folder containing path, i.e. <owner>
// for a path under /Workspace/Users/<owner>. ok is false when path is not under a user
// home folder.
//
// Paths are always /Workspace-prefixed here: PrependWorkspacePrefix runs in the
// initialize phase (before this deploy-phase mutator) and rewrites a bare /Users/...
// to /Workspace/Users/..., so the /Workspace/Users/ check below is sufficient.
func userHomeOwner(path string) (owner string, ok bool) {
	const prefix = "/Workspace/Users/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	owner, _, _ = strings.Cut(path[len(prefix):], "/")
	return owner, owner != ""
}

// deployingUserName returns the user performing the deploy, or "" when not yet resolved.
func deployingUserName(b *bundle.Bundle) string {
	if b.Config.Workspace.CurrentUser == nil {
		return ""
	}
	return b.Config.Workspace.CurrentUser.UserName
}

// isDeployingUser reports whether p is the user performing the deploy.
func isDeployingUser(b *bundle.Bundle, p resources.Permission) bool {
	deployer := deployingUserName(b)
	return permissionMatchesIdentity(p, deployer)
}

func permissionMatchesIdentity(p resources.Permission, identity string) bool {
	return identity != "" && (p.UserName == identity || p.ServicePrincipalName == identity)
}
