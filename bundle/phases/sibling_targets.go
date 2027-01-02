package phases

import (
	"cmp"
	"context"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"golang.org/x/sync/errgroup"
)

// Sibling targets are only links on the deployment's page, so a slow workspace must not slow the
// deploy down for them: the lookups all together, and the write of the stored list, each get
// siblingTargetsTimeout, with at most siblingLookupParallelism lookups at a time.
const (
	siblingTargetsTimeout    = 5 * time.Second
	siblingLookupParallelism = 8
)

// LookUpSiblingTargets looks up, in the background, the bundle's other targets in the same
// workspace for the Deployments UI to link to from this deployment. ctx must already carry the
// command's user agent, since requests made in the background on an earlier ctx can drop it.
//
// With no other target to look up, it still delivers an empty result, which clears a list stored by
// an earlier deploy.
func LookUpSiblingTargets(ctx context.Context, b *bundle.Bundle) <-chan []dms.SiblingLookup {
	if b.LoadedTargets == nil {
		return nil
	}
	siblings := sameWorkspaceSiblings(b.LoadedTargets, b.Config.Bundle.Target)
	result := make(chan []dms.SiblingLookup, 1)
	user := b.Config.Workspace.CurrentUser
	w := b.WorkspaceClient(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, siblingTargetsTimeout)
		defer cancel()
		result <- lookUpSiblingTargets(ctx, w, siblings, user)
	}()
	return result
}

func lookUpSiblingTargets(ctx context.Context, w *databricks.WorkspaceClient, siblings []targetLocation, user *config.User) []dms.SiblingLookup {
	lookups := make([]*dms.SiblingLookup, len(siblings))
	var g errgroup.Group
	g.SetLimit(siblingLookupParallelism)
	for i, sibling := range siblings {
		g.Go(func() error {
			lookups[i] = lookUpSiblingTarget(ctx, w, sibling, user)
			return nil
		})
	}
	_ = g.Wait()

	var result []dms.SiblingLookup
	for _, l := range lookups {
		if l != nil {
			result = append(result, *l)
		}
	}
	return result
}

// sameWorkspaceSiblings returns the targets other than current that deploy to its workspace, by
// name, at most MaxSiblingTargets of them. Targets elsewhere are left out before the cap, so the
// cap bounds both the lookups and the list stored. With the same host and workspace ID, a
// different profile or Azure workspace resource ID can still point at a different workspace, so it
// is left out too rather than linked to the wrong place.
func sameWorkspaceSiblings(loaded *config.LoadedTargets, current string) []targetLocation {
	own := newTargetLocation(loaded, current)
	var siblings []targetLocation
	for _, name := range slices.Sorted(maps.Keys(loaded.Targets)) {
		loc := newTargetLocation(loaded, name)
		if name != current && canonicalHost(loc.host) == canonicalHost(own.host) && loc.workspaceID == own.workspaceID &&
			strings.EqualFold(loc.azureResourceID, own.azureResourceID) && loc.profile == own.profile {
			siblings = append(siblings, loc)
		}
	}
	return siblings[:min(len(siblings), dms.MaxSiblingTargets)]
}

// lookUpSiblingTarget returns what there is to record for the target, or nil to leave it out.
func lookUpSiblingTarget(ctx context.Context, w *databricks.WorkspaceClient, sibling targetLocation, user *config.User) *dms.SiblingLookup {
	name := sibling.name
	statePath, ok := siblingStatePath(sibling, user)
	if !ok {
		log.Debugf(ctx, "Sibling target %s: state path %s has a reference that is only resolved when deploying it", name, statePath)
		return &dms.SiblingLookup{Target: dms.SiblingTarget{TargetName: name}, Unknown: true}
	}
	deploymentID, err := dms.GetDeploymentIDAtStatePath(ctx, w, statePath)
	if err != nil {
		log.Debugf(ctx, "Sibling target %s: looking up its deployment at %s: %s", name, statePath, err)
		return &dms.SiblingLookup{Target: dms.SiblingTarget{TargetName: name}, Unknown: true}
	}
	if deploymentID == "" {
		return nil
	}
	return &dms.SiblingLookup{Target: dms.SiblingTarget{TargetName: name, DeploymentID: deploymentID}}
}

// targetLocation is where the target name deploys to, as configured: its values override the
// top-level ones as SelectTarget would merge them.
type targetLocation struct {
	name        string
	host        string
	workspaceID string
	profile     string
	bundleName  string
	rootPath    string
	statePath   string

	// azureResourceID can pick the target's workspace on its own, with no host.
	azureResourceID string
}

func newTargetLocation(loaded *config.LoadedTargets, name string) targetLocation {
	t := loaded.Targets[name]
	loc := targetLocation{
		name:       name,
		profile:    loaded.Workspace.Profile,
		bundleName: loaded.BundleName,
		rootPath:   loaded.Workspace.RootPath,
		statePath:  loaded.Workspace.StatePath,

		azureResourceID: loaded.Workspace.AzureResourceID,
	}
	loc.host, loc.workspaceID = config.TargetHostAndWorkspaceID(&loaded.Workspace, t)
	if t != nil && t.Workspace != nil {
		loc.azureResourceID = cmp.Or(t.Workspace.AzureResourceID, loc.azureResourceID)
		loc.profile = cmp.Or(t.Workspace.Profile, loc.profile)
		loc.rootPath = cmp.Or(t.Workspace.RootPath, loc.rootPath)
		loc.statePath = cmp.Or(t.Workspace.StatePath, loc.statePath)
	}
	if t != nil && t.Bundle != nil {
		loc.bundleName = cmp.Or(t.Bundle.Name, loc.bundleName)
	}
	return loc
}

// canonicalHost returns a configured host, which may leave out the scheme, in the form profile
// matching compares it, lowercased, or "" if there is none.
func canonicalHost(host string) string {
	if host == "" {
		return ""
	}
	return strings.ToLower(profile.CanonicalHost(host))
}

// siblingStatePath returns the state path the target at loc deploys to, with the defaults and
// references Initialize fills in when the target is the one deployed: the root path defaults to
// ~/.bundle/<bundle name>/<target> and the state path to <root path>/state, ~ is the user's home
// folder, an absolute path gets the /Workspace prefix, and the bundle's name and target, the root
// path and the current user are substituted.
// The current user is the one deploying now, which is who deploys the target only if its
// deployer is the same. ok is false if a reference is left, such as a variable, whose value is
// only known when the target itself is deployed. An explicit state path that does not refer to the
// root path is resolved even when the root path cannot be.
func siblingStatePath(loc targetLocation, user *config.User) (string, bool) {
	var userValue dyn.Value
	if user != nil && user.User != nil {
		var err error
		userValue, err = convert.FromTyped(user, dyn.NilValue)
		if err != nil {
			return "", false
		}
	}
	values := map[string]string{
		"bundle.name":        loc.bundleName,
		"bundle.target":      loc.name,
		"bundle.environment": loc.name,
	}

	rootPath := cmp.Or(loc.rootPath, "~/.bundle/${bundle.name}/${bundle.target}")
	rootOK := true
	if after, found := strings.CutPrefix(rootPath, "~/"); found {
		if user == nil || user.User == nil || user.UserName == "" {
			rootOK = false
		} else {
			rootPath = path.Join("/Workspace/Users", user.UserName, after)
		}
	}
	if rootOK {
		rootPath, rootOK = resolveSiblingPath(siblingWorkspacePath(rootPath), values, userValue)
	}
	// An explicit state path needs the root path only if it refers to it, which then stays unresolved.
	if rootOK {
		values["workspace.root_path"] = rootPath
	} else if loc.statePath == "" {
		return rootPath, false
	}
	statePath := cmp.Or(loc.statePath, path.Join(rootPath, "state"))
	return resolveSiblingPath(siblingWorkspacePath(statePath), values, userValue)
}

// siblingWorkspacePath returns p as PrependWorkspacePrefix and then RewriteWorkspacePrefix leave it
// before references are resolved, so the lookup uses the path the target's own deploy reads.
func siblingWorkspacePath(p string) string {
	return mutator.RemoveWorkspacePrefix(mutator.PrependWorkspacePrefixTo(p))
}

// resolveSiblingPath substitutes the references in s to values and to fields of user, under
// workspace.current_user. ok is false if a reference is left.
func resolveSiblingPath(s string, values map[string]string, user dyn.Value) (string, bool) {
	v, err := dynvar.Resolve(dyn.V(s), func(p dyn.Path) (dyn.Value, error) {
		if value, ok := values[p.String()]; ok {
			return dyn.V(value), nil
		}
		if len(p) > 2 && p[0].Key() == "workspace" && p[1].Key() == "current_user" {
			if v, err := dyn.GetByPath(user, p[2:]); err == nil {
				return v, nil
			}
		}
		return dyn.InvalidValue, dynvar.ErrSkipResolution
	})
	if err != nil {
		return s, false
	}
	out, ok := v.AsString()
	return out, ok && !dynvar.ContainsVariableReference(out)
}

// recordSiblingTargets stores the bundle's other targets on the deployment, for the Deployments
// UI to link to. A target whose lookup could not tell keeps the entry the service holds for it,
// and nothing is written when the list is unchanged. The targets are only links, so an error,
// including the service not accepting them yet, is logged and the deploy goes on.
func recordSiblingTargets(ctx context.Context, b *bundle.Bundle, deploymentID string, created bool) {
	pending := b.DeploymentBundle.SiblingTargets
	if pending == nil {
		return
	}
	b.DeploymentBundle.SiblingTargets = nil
	lookups := <-pending

	// A target that shares this deployment's state path is this deployment, not a sibling.
	lookups = slices.DeleteFunc(lookups, func(l dms.SiblingLookup) bool { return l.Target.DeploymentID == deploymentID })

	// A deployment created by this deploy has no sibling targets yet.
	read := created || b.DeploymentBundle.SiblingTargetsRead
	targets, write := siblingTargetsToStore(b.DeploymentBundle.StoredSiblingTargets, read, lookups)
	if !write {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, siblingTargetsTimeout)
	defer cancel()
	w := b.WorkspaceClient(ctx)
	if err := dms.UpdateSiblingTargets(ctx, w, deploymentID, targets); err != nil {
		log.Debugf(ctx, "Could not record sibling targets: %s", err)
	}
}

// siblingTargetsToStore returns the sibling targets to store and whether they differ from the
// stored ones. If reading the stored list at startup failed, read is false and the list is left
// untouched rather than risk dropping targets that could not be read.
func siblingTargetsToStore(stored []dms.SiblingTarget, read bool, lookups []dms.SiblingLookup) ([]dms.SiblingTarget, bool) {
	if !read {
		return nil, false
	}
	targets := dms.MergeSiblingTargets(stored, lookups)
	return targets, !slices.Equal(targets, stored)
}
