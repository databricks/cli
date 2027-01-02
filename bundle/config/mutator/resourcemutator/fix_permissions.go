package resourcemutator

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/iamutil"
)

const (
	isOwner   = "IS_OWNER"
	canManage = "CAN_MANAGE"
)

// Which resources support IS_OWNER permission.
var hasIsOwner = map[string]bool{
	"jobs":           true,
	"pipelines":      true,
	"sql_warehouses": true,
}

var ignoredResources = map[string]bool{
	"secret_scopes": true,
	// Cluster policies only support CAN_USE; injecting the current user as
	// CAN_MANAGE/IS_OWNER would be rejected by the permissions API.
	"cluster_policies": true,
}

// When processing permissions, we need to implement these constraints:
// 1. There should be no more than one IS_OWNER settings for a given resource.
// 2. We should automatically add IS_OWNER for current user (for resources that support it) or CAN_MANAGE permission.
//    Terraform will do this, so doing this early makes request equal between terraform and direct.
// 3. We prefer to add IS_OWNER, unless there already is one, in which case we fallback to CAN_MANAGE.
// 4. Current user cannot have both CAN_MANAGE and IS_OWNER, we've seen backend failing with
//    "Error: cannot create permissions: Permissions being set for UserName([USERNAME]) are ambiguous"
//    Since terraform adds IS_OWNER permission when there is not one, regardless of CAN_MANAGE presence,
//    he above error can occur. We thus add another bit of logic: we upgrade CAN_MANAGE to IS_OWNER when we can.
// 5. Any given principal should have at most one permission level set.

type fixPermissions struct{}

// This mutator ensures the current user has the correct permissions for deployed resources.
func FixPermissions() bundle.Mutator {
	return &fixPermissions{}
}

func (m *fixPermissions) Name() string {
	return "FixPermissions"
}

func processPermissions(currentUser string, diags *diag.Diagnostics, declarations map[string]map[string][]bundle.PermissionDeclaration) dyn.MapFunc {
	return func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		// Extract resource type from path: resources.<resource_type>.<resource_name>.permissions
		if len(p) != 4 || p[0].Key() != "resources" || p[3].Key() != "permissions" {
			return v, nil
		}

		resourceType := p[1].Key()
		if ignoredResources[resourceType] {
			return v, nil
		}

		v, err := ensureCurrentUserMgmtPermissions(v, currentUser, resourceType)
		if err != nil {
			return v, err
		}

		v, declared, entryDiags := useMaximumLevel(p, v)
		*diags = diags.Extend(entryDiags)
		recordDeclarations(declarations, "resources."+resourceType+"."+p[2].Key(), declared)
		return v, nil
	}
}

// recordDeclarations records the principals of a resource that are declared more than once.
// A later run, such as the one after Python mutators, sees an earlier run's declarations of a
// principal merged into one entry, so it adds its own to the recorded ones. A principal it no
// longer sees was removed, and its record goes with it.
func recordDeclarations(declarations map[string]map[string][]bundle.PermissionDeclaration, resourceKey string, declared map[string][]bundle.PermissionDeclaration) {
	recorded := declarations[resourceKey]
	merged := make(map[string][]bundle.PermissionDeclaration)
	for principal, entries := range declared {
		// An entry the record already has is an earlier run's declaration seen again, once per
		// recorded copy; an entry repeated through a YAML alias has the same location each time.
		all := slices.Clone(recorded[principal])
		seen := make(map[bundle.PermissionDeclaration]int)
		for _, entry := range recorded[principal] {
			seen[entry]++
		}
		for _, entry := range entries {
			if seen[entry] > 0 {
				seen[entry]--
				continue
			}
			all = append(all, entry)
		}
		if len(all) > 1 {
			merged[principal] = all
		}
	}
	if len(merged) == 0 {
		delete(declarations, resourceKey)
		return
	}
	declarations[resourceKey] = merged
}

func readUser(v dyn.Value) string {
	userName, _ := dyn.GetValue(v, "user_name").AsString()
	if userName != "" {
		return userName
	}
	servicePrincipalName, _ := dyn.GetValue(v, "service_principal_name").AsString()
	return servicePrincipalName
}

// principalFields are the principal fields of a permission, in the order readPrincipal prefers them.
var principalFields = []string{"user_name", "service_principal_name", "group_name"}

const (
	referenceSummary         = "permission given as a reference to another entry is ignored"
	referenceDetail          = "Write the entry out with level and one of user_name, group_name or service_principal_name"
	noLevelSummary           = "permission without a level is ignored"
	noLevelDetail            = "Set level"
	noPrincipalSummary       = "permission without a principal is ignored"
	noPrincipalDetail        = "Set one of user_name, group_name or service_principal_name"
	severalPrincipalsSummary = "permission names more than one principal"
	onePrincipalPerEntry     = "Use one entry per principal."
)

// choosePrincipal returns the first of principalFields that is set (empty if none) and the
// other principal fields that are set, which the permission ignores.
func choosePrincipal(value func(field string) string) (field string, ignored []string) {
	for _, f := range principalFields {
		if value(f) == "" {
			continue
		}
		if field == "" {
			field = f
		} else {
			ignored = append(ignored, f)
		}
	}
	return field, ignored
}

// readPrincipal returns an identity key, the declared field, and ignored principal fields.
// A UUID user_name is keyed as service_principal_name, but its declared field stays user_name.
func readPrincipal(v dyn.Value) (principal, field string, ignored []string) {
	value := func(f string) string {
		s, _ := dyn.GetValue(v, f).AsString()
		return s
	}
	field, ignored = choosePrincipal(value)
	if field == "" {
		return "", "", nil
	}
	user, sp := iamutil.NormalizePrincipal(value("user_name"), value("service_principal_name"))
	if user != "" {
		return "user_name:" + user, field, ignored
	}
	if sp != "" {
		return "service_principal_name:" + sp, field, ignored
	}
	return field + ":" + value(field), field, ignored
}

// PermissionPrincipal returns the identity FixPermissions merges a permission's entries by, and
// keys bundle.PermissionDeclarations by, or empty if the permission names no principal.
func PermissionPrincipal(v dyn.Value) string {
	principal, _, _ := readPrincipal(v)
	return principal
}

func ensureCurrentUserMgmtPermissions(permissions dyn.Value, currentUser, resourceType string) (dyn.Value, error) {
	currentUserHasIsOwner := false
	currentUserIndCanManage := -1
	canAddIsOwner := hasIsOwner[resourceType]

	permissionArray, ok := permissions.AsSequence()
	if !ok {
		return permissions, nil
	}

	for ind, permission := range permissionArray {
		level, ok := dyn.GetValue(permission, "level").AsString()
		if !ok {
			continue
		}
		user := readUser(permission)
		if level == isOwner {
			canAddIsOwner = false
			if user == currentUser {
				currentUserHasIsOwner = true
			}
		}
		if user == currentUser && level == canManage {
			currentUserIndCanManage = ind
		}
	}

	if currentUserHasIsOwner {
		return dyn.V(permissionArray), nil
	}

	if canAddIsOwner {
		if currentUserIndCanManage >= 0 {
			// Upgrade current user's CAN_MANAGE to IS_OWNER. We do this because terraform will add IS_OWNER if it does not see one
			// and that may confuse backend. We can stop doing it when removed terraform.
			v, _ := dyn.Set(permissionArray[currentUserIndCanManage], "level", dyn.V(isOwner))
			permissionArray[currentUserIndCanManage] = v
		} else {
			permissionArray = append(permissionArray, createPermission(currentUser, isOwner))
		}
		return dyn.V(permissionArray), nil
	}

	if currentUserIndCanManage < 0 {
		permissionArray = append(permissionArray, createPermission(currentUser, canManage))
	}

	return dyn.V(permissionArray), nil
}

// useMaximumLevel keeps one entry per principal, with its highest level. It drops entries
// without a level or a principal and keeps one principal of an entry that names several,
// warning about each so that what the user wrote doesn't disappear without a trace. It also
// returns the declarations of each principal it keeps, with a location, keyed by principal; a
// principal whose entries have no location, such as one a mutator added, has an empty list.
func useMaximumLevel(path dyn.Path, permissions dyn.Value) (dyn.Value, map[string][]bundle.PermissionDeclaration, diag.Diagnostics) {
	permissionArray, ok := permissions.AsSequence()
	if !ok {
		return permissions, nil, nil
	}
	declared := make(map[string][]bundle.PermissionDeclaration)

	levelPerPrincipal := make(map[string]string)
	maxPermission := make(map[string]dyn.Value)
	var principals []string
	var diags diag.Diagnostics

	for i, permission := range permissionArray {
		// A whole-entry reference is still unresolved here, and this drops it.
		if ref, ok := permission.AsString(); ok && dynvar.IsPureVariableReference(ref) {
			diags = diags.Extend(ignoredEntryWarning(path, i, permission, referenceSummary, referenceDetail))
			continue
		}

		level, _ := dyn.GetValue(permission, "level").AsString()
		if level == "" {
			diags = diags.Extend(ignoredEntryWarning(path, i, permission, noLevelSummary, noLevelDetail))
			continue
		}

		principal, field, ignored := readPrincipal(permission)
		if principal == "" {
			diags = diags.Extend(ignoredEntryWarning(path, i, permission, noPrincipalSummary, noPrincipalDetail))
			continue
		}
		if len(ignored) > 0 {
			detail := fmt.Sprintf("Only %s is used; %s ignored. %s", field, strings.Join(ignored, ", "), onePrincipalPerEntry)
			diags = diags.Extend(ignoredEntryWarning(path, i, permission, severalPrincipalsSummary, detail))
		}
		// Entries without a location were added by mutators, not declared.
		if location := permission.Location(); location.File != "" {
			declared[principal] = append(declared[principal], bundle.PermissionDeclaration{Location: location, Level: level})
		} else if _, ok := declared[principal]; !ok {
			declared[principal] = nil
		}
		_, ok = maxPermission[principal]
		if !ok {
			principals = append(principals, principal)
		}
		maxLevel := resources.GetMaxLevel(levelPerPrincipal[principal], level)
		if maxLevel != levelPerPrincipal[principal] {
			maxPermission[principal] = permission
		}
		levelPerPrincipal[principal] = maxLevel
	}

	var newPermissions []dyn.Value

	for _, principal := range principals {
		original := maxPermission[principal]
		level := levelPerPrincipal[principal]
		// Emit the winning declaration under its original field to retain its source location.
		if user, _ := dyn.GetValue(original, "user_name").AsString(); iamutil.IsServicePrincipalName(user) {
			principal = "user_name:" + user
		}
		permission := createPermissionFromPrincipal(principal, level)
		// Keep the original so config-remote-sync can write back through its source location.
		if reflect.DeepEqual(original.AsAny(), permission.AsAny()) {
			permission = original
		}
		newPermissions = append(newPermissions, permission)
	}

	return dyn.V(newPermissions), declared, diags
}

// ignoredEntryWarning reports what FixPermissions ignores in the entry at path[i]. Entries
// without a location are copies of top-level permissions (WarnIgnoredBundlePermissions
// reports those) or were added by a mutator, so there is nothing to point the user at.
func ignoredEntryWarning(path dyn.Path, i int, permission dyn.Value, summary, detail string) diag.Diagnostics {
	if len(permission.Locations()) == 0 {
		return nil
	}
	diags := diag.Warningf("%s", summary)
	diags[0].Detail = detail
	diags[0].Locations = permission.Locations()
	diags[0].Paths = dyn.ToStructPaths(path.Append(dyn.Index(i)))
	return diags
}

func createPermission(user, level string) dyn.Value {
	permission := map[string]dyn.Value{
		"level": dyn.V(level),
	}

	// Determine if currentUser is a service principal or user
	if iamutil.IsServicePrincipalName(user) {
		permission["service_principal_name"] = dyn.V(user)
	} else {
		permission["user_name"] = dyn.V(user)
	}

	return dyn.V(permission)
}

func createPermissionFromPrincipal(principal, level string) dyn.Value {
	permission := map[string]dyn.Value{
		"level": dyn.V(level),
	}

	items := strings.SplitN(principal, ":", 2)
	field := items[0]
	value := items[1]
	permission[field] = dyn.V(value)
	return dyn.V(permission)
}

func (m *fixPermissions) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// CurrentUser is populated by PopulateCurrentUser early in the initialize phase.
	// It can be nil when this mutator runs outside that phase (e.g. NormalizeResources
	// after PythonMutator); there is no user to add as owner, so skip.
	if b.Config.Workspace.CurrentUser == nil {
		return nil
	}
	currentUser := b.Config.Workspace.CurrentUser.UserName

	var diags diag.Diagnostics
	if b.PermissionDeclarations == nil {
		b.PermissionDeclarations = make(map[string]map[string][]bundle.PermissionDeclaration)
	}
	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		// Use MapByPattern to directly process permissions arrays
		return dyn.MapByPattern(v, dyn.NewPattern(
			dyn.Key("resources"),
			dyn.AnyKey(),
			dyn.AnyKey(),
			dyn.Key("permissions"),
		), processPermissions(currentUser, &diags, b.PermissionDeclarations))
	})

	// A resource whose permissions a mutator removed since an earlier run is not visited above.
	// One that is missing altogether keeps its record: the run after Python mutators sees only
	// the resources they changed.
	for resourceKey := range b.PermissionDeclarations {
		parts := strings.SplitN(resourceKey, ".", 3)
		resourcePath := dyn.NewPath(dyn.Key(parts[0]), dyn.Key(parts[1]), dyn.Key(parts[2]))
		resource, err := dyn.GetByPath(b.Config.Value(), resourcePath)
		if err != nil || !resource.IsValid() {
			continue
		}
		if permissions := resource.Get("permissions"); permissions.Kind() != dyn.KindSequence {
			delete(b.PermissionDeclarations, resourceKey)
		}
	}

	// Report resources in path order, independent of the order they are visited in; the
	// stable sort keeps a resource's entries in index order.
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		return strings.Compare(a.Paths[0].Parent().String(), b.Paths[0].Parent().String())
	})

	return diags.Extend(diag.FromErr(err))
}
