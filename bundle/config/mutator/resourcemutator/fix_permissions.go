package resourcemutator

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/iam"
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

// permission is a permission entry: a level and the principal it is granted to.
type permission struct {
	level                string
	userName             string
	servicePrincipalName string
	groupName            string
}

func (p permission) user() string {
	if p.userName != "" {
		return p.userName
	}
	return p.servicePrincipalName
}

// principalFields are the principal fields of a permission, in the order principal prefers them.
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

// value returns the principal field f of p.
func (p permission) value(f string) string {
	switch f {
	case "user_name":
		return p.userName
	case "service_principal_name":
		return p.servicePrincipalName
	case "group_name":
		return p.groupName
	}
	return ""
}

// principal returns an identity key in the form "<field>:<name>" ("" if there is none), the
// declared field, and the other principal fields that are set (the permission ignores them).
// A UUID user_name is keyed as service_principal_name, but its declared field stays user_name.
func (p permission) principal() (principal, field string, ignored []string) {
	field, ignored = choosePrincipal(p.value)
	if field == "" {
		return "", "", nil
	}
	user, sp := iamutil.NormalizePrincipal(p.userName, p.servicePrincipalName)
	if user != "" {
		return "user_name:" + user, field, ignored
	}
	if sp != "" {
		return "service_principal_name:" + sp, field, ignored
	}
	return field + ":" + p.value(field), field, ignored
}

// processPermissions returns the processed permissions and, for each of them, the index of
// the input entry it keeps as is (with its locations), or -1 for a new entry.
func processPermissions(currentUser, resourceType string, permissions []permission) ([]permission, []int) {
	original := slices.Clone(permissions)
	processed, sources := useMaximumLevel(ensureCurrentUserMgmtPermissions(permissions, currentUser, resourceType))
	for i, k := range sources {
		if k >= len(original) || original[k] != processed[i] {
			sources[i] = -1
		}
	}
	return processed, sources
}

func ensureCurrentUserMgmtPermissions(permissions []permission, currentUser, resourceType string) []permission {
	currentUserHasIsOwner := false
	currentUserIndCanManage := -1
	canAddIsOwner := hasIsOwner[resourceType]

	for ind, p := range permissions {
		if p.level == "" {
			continue
		}
		user := p.user()
		if p.level == isOwner {
			canAddIsOwner = false
			if user == currentUser {
				currentUserHasIsOwner = true
			}
		}
		if user == currentUser && p.level == canManage {
			currentUserIndCanManage = ind
		}
	}

	if currentUserHasIsOwner {
		return permissions
	}

	if canAddIsOwner {
		if currentUserIndCanManage >= 0 {
			// Upgrade current user's CAN_MANAGE to IS_OWNER. We do this because terraform will add IS_OWNER if it does not see one
			// and that may confuse backend. We can stop doing it when removed terraform.
			permissions[currentUserIndCanManage].level = isOwner
		} else {
			permissions = append(permissions, createPermission(currentUser, isOwner))
		}
		return permissions
	}

	if currentUserIndCanManage < 0 {
		permissions = append(permissions, createPermission(currentUser, canManage))
	}

	return permissions
}

// useMaximumLevel keeps one entry per principal, with the maximum level. For each entry it
// also returns the index of the input entry that sets the level.
func useMaximumLevel(permissions []permission) ([]permission, []int) {
	levelPerPrincipal := make(map[string]string)
	maxIndex := make(map[string]int)
	var principals []string

	for i, p := range permissions {
		if p.level == "" {
			continue
		}

		principal, _, _ := p.principal()
		if principal == "" {
			continue
		}
		if _, ok := maxIndex[principal]; !ok {
			principals = append(principals, principal)
		}
		maxLevel := resources.GetMaxLevel(levelPerPrincipal[principal], p.level)
		if maxLevel != levelPerPrincipal[principal] {
			maxIndex[principal] = i
		}
		levelPerPrincipal[principal] = maxLevel
	}

	var newPermissions []permission
	var sources []int
	for _, principal := range principals {
		index, level := maxIndex[principal], levelPerPrincipal[principal]
		// Emit the winning declaration under its original field to retain its source location.
		if user := permissions[index].userName; iamutil.IsServicePrincipalName(user) {
			principal = "user_name:" + user
		}
		newPermissions = append(newPermissions, createPermissionFromPrincipal(principal, level))
		sources = append(sources, index)
	}

	return newPermissions, sources
}

func createPermission(user, level string) permission {
	// Determine if currentUser is a service principal or user
	if iamutil.IsServicePrincipalName(user) {
		return permission{level: level, servicePrincipalName: user}
	}
	return permission{level: level, userName: user}
}

func createPermissionFromPrincipal(principal, level string) permission {
	items := strings.SplitN(principal, ":", 2)
	field := items[0]
	value := items[1]
	p := permission{level: level}
	switch field {
	case "user_name":
		p.userName = value
	case "service_principal_name":
		p.servicePrincipalName = value
	case "group_name":
		p.groupName = value
	}
	return p
}

// ignoredEntryWarnings reports what useMaximumLevel ignores in the entries of the permissions
// at path, as written. Entries without a location are copies of top-level permissions
// (WarnIgnoredBundlePermissions reports those) or were added by a mutator, so there is
// nothing to point the user at.
func ignoredEntryWarnings(b *bundle.Bundle, path *structpath.PathNode, permissions []permission) diag.Diagnostics {
	var diags diag.Diagnostics
	for i, p := range permissions {
		entryPath := structpath.NewIndex(path, i)
		locations := b.Config.GetLocationsOfExact(entryPath)
		if len(locations) == 0 {
			continue
		}
		var summary, detail string
		principal, field, ignored := p.principal()
		switch {
		case b.Config.IsReferenceAt(entryPath):
			// A whole-entry reference is still unresolved here, and this drops it.
			summary, detail = referenceSummary, referenceDetail
		case p.level == "":
			summary, detail = noLevelSummary, noLevelDetail
		case principal == "":
			summary, detail = noPrincipalSummary, noPrincipalDetail
		case len(ignored) > 0:
			summary = severalPrincipalsSummary
			detail = fmt.Sprintf("Only %s is used; %s ignored. %s", field, strings.Join(ignored, ", "), onePrincipalPerEntry)
		default:
			continue
		}
		d := diag.Warningf("%s", summary)
		d[0].Detail = detail
		d[0].Locations = locations
		d[0].Paths = []*structpath.PathNode{entryPath}
		diags = diags.Extend(d)
	}
	return diags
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
	type sequenceUpdate struct {
		path    *structpath.PathNode
		sources [][]int
	}
	var updates []sequenceUpdate
	b.Config.Resources.IterateAllPermissions(func(typ, name string, perms config.PermissionList) bool {
		if ignoredResources[typ] || perms.IsNil() {
			return true
		}

		permissions := make([]permission, 0, perms.Len())
		for i := range perms.Len() {
			p := perms.At(i)
			permissions = append(permissions, permission{
				level:                string(p.Level),
				userName:             p.UserName,
				servicePrincipalName: p.ServicePrincipalName,
				groupName:            p.GroupName,
			})
		}

		path := structpath.NewPath(nil, "resources", typ, name, "permissions")
		diags = diags.Extend(ignoredEntryWarnings(b, path, permissions))

		processed, sources := processPermissions(currentUser, typ, permissions)
		out := make([]resources.Permission, 0, len(processed))
		for _, p := range processed {
			out = append(out, resources.Permission{
				Level:                iam.PermissionLevel(p.level),
				UserName:             p.userName,
				ServicePrincipalName: p.servicePrincipalName,
				GroupName:            p.groupName,
			})
		}
		perms.Set(out)

		// Keep the locations of an entry that is kept as is: config-remote-sync writes it back there.
		seq := make([][]int, len(sources))
		for i, k := range sources {
			if k >= 0 {
				seq[i] = []int{k}
			}
		}
		updates = append(updates, sequenceUpdate{path, seq})
		return true
	})
	// In one batch, so that the locations of all resources are copied once and not once
	// per resource.
	b.Config.Update(func(sv *structvar.StructVar) {
		for _, u := range updates {
			sv.UpdateSequence(u.path, u.sources)
		}
	})

	// Report resources in path order, independent of the order they are visited in; the
	// stable sort keeps a resource's entries in index order.
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		return strings.Compare(a.Paths[0].Parent().String(), b.Paths[0].Parent().String())
	})

	return diags
}
