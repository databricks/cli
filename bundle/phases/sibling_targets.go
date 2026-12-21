package phases

import (
	"cmp"
	"context"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"golang.org/x/sync/errgroup"
)

// Sibling targets are only links on the deployment's page, so a slow workspace must not slow the
// deploy down for them: the lookups all together, and the read and write of the stored list, each
// get siblingTargetsTimeout, with at most siblingLookupParallelism lookups at a time.
const (
	siblingTargetsTimeout    = 5 * time.Second
	siblingLookupParallelism = 8
)

// LookUpSiblingTargets looks up, in the background, the bundle's other targets in the same
// workspace for the Deployments UI to link to from this deployment. ctx must already carry the
// command's user agent, since requests made in the background on an earlier ctx can drop it.
//
// It returns nil when the configuration has no other target, so such a deploy makes no request
// for them, not even to read what the deployment holds.
func LookUpSiblingTargets(ctx context.Context, b *bundle.Bundle) <-chan []dms.SiblingLookup {
	loaded := b.LoadedTargets
	current := b.Config.Bundle.Target
	if loaded == nil {
		return nil
	}
	if _, ok := loaded.Targets[current]; len(loaded.Targets) == 0 || (len(loaded.Targets) == 1 && ok) {
		return nil
	}
	result := make(chan []dms.SiblingLookup, 1)
	user := b.Config.Workspace.CurrentUser
	w := b.WorkspaceClient(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, siblingTargetsTimeout)
		defer cancel()
		result <- lookUpSiblingTargets(ctx, w, loaded, current, user)
	}()
	return result
}

func lookUpSiblingTargets(ctx context.Context, w *databricks.WorkspaceClient, loaded *config.LoadedTargets, current string, user *config.User) []dms.SiblingLookup {
	names := slices.DeleteFunc(slices.Sorted(maps.Keys(loaded.Targets)), func(name string) bool { return name == current })
	names = names[:min(len(names), dms.MaxSiblingTargets)]

	own := newTargetLocation(loaded, current)
	lookups := make([]*dms.SiblingLookup, len(names))
	var g errgroup.Group
	g.SetLimit(siblingLookupParallelism)
	for i, name := range names {
		g.Go(func() error {
			lookups[i] = lookUpSiblingTarget(ctx, w, own, newTargetLocation(loaded, name), name, user)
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

// lookUpSiblingTarget returns what there is to record for the target, or nil to leave it out.
func lookUpSiblingTarget(ctx context.Context, w *databricks.WorkspaceClient, own, sibling targetLocation, name string, user *config.User) *dms.SiblingLookup {
	ownHost := hostname(own.host)
	siblingHost := hostname(sibling.host)
	if siblingHost != ownHost || sibling.workspaceID != own.workspaceID {
		return nil
	}
	// With the same host and workspace ID, different profiles can still point at different
	// workspaces, so the target is left out rather than linked to the wrong place.
	if sibling.profile != own.profile {
		return nil
	}

	statePath, ok := siblingStatePath(sibling, name, user)
	if !ok {
		log.Debugf(ctx, "Sibling target %s: state path %s has a reference that is only resolved when deploying it", name, statePath)
		return &dms.SiblingLookup{Target: dms.SiblingTarget{TargetName: name}, Unknown: true}
	}
	deploymentID, err := dms.GetDeploymentIDAtStatePath(ctx, w, statePath)
	if err != nil {
		log.Debugf(ctx, "Sibling target %s: looking up its deployment: %s", name, err)
		return &dms.SiblingLookup{Target: dms.SiblingTarget{TargetName: name}, Unknown: true}
	}
	if deploymentID == "" {
		return nil
	}
	return &dms.SiblingLookup{Target: dms.SiblingTarget{TargetName: name, DeploymentID: deploymentID}}
}

// targetLocation is where a target deploys to, as configured: its values override the top-level
// ones as SelectTarget would merge them.
type targetLocation struct {
	host        string
	workspaceID string
	profile     string
	bundleName  string
	rootPath    string
	statePath   string
}

func newTargetLocation(loaded *config.LoadedTargets, name string) targetLocation {
	t := loaded.Targets[name]
	loc := targetLocation{
		profile:    loaded.Workspace.Profile,
		bundleName: loaded.BundleName,
		rootPath:   loaded.Workspace.RootPath,
		statePath:  loaded.Workspace.StatePath,
	}
	loc.host, loc.workspaceID = config.TargetHostAndWorkspaceID(&loaded.Workspace, t)
	if t != nil && t.Workspace != nil {
		loc.profile = cmp.Or(t.Workspace.Profile, loc.profile)
		loc.rootPath = cmp.Or(t.Workspace.RootPath, loc.rootPath)
		loc.statePath = cmp.Or(t.Workspace.StatePath, loc.statePath)
	}
	if t != nil && t.Bundle != nil {
		loc.bundleName = cmp.Or(t.Bundle.Name, loc.bundleName)
	}
	return loc
}

// hostname returns the lowercase hostname of a configured host, which may leave out the scheme,
// or "" if there is none.
func hostname(host string) string {
	if host == "" {
		return ""
	}
	if !strings.Contains(host, "://") {
		host = "https://" + host
	}
	u, err := url.Parse(host)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// siblingStatePath returns the state path target name deploys to, with the defaults and
// references Initialize fills in when the target is the one deployed: the root path defaults to
// ~/.bundle/<bundle name>/<target> and the state path to <root path>/state, ~ is the user's home
// folder, and the bundle's name and target, the root path and the current user are substituted.
// The current user is the one deploying now, which is who deploys the target only if its
// deployer is the same. ok is false if a reference is left, such as a variable, whose value is
// only known when the target itself is deployed.
func siblingStatePath(loc targetLocation, name string, user *config.User) (string, bool) {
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
		"bundle.target":      name,
		"bundle.environment": name,
	}

	rootPath := rewriteSiblingPathPrefix(cmp.Or(loc.rootPath, "~/.bundle/${bundle.name}/${bundle.target}"))
	if after, found := strings.CutPrefix(rootPath, "~/"); found {
		if user == nil || user.User == nil || user.UserName == "" {
			return rootPath, false
		}
		rootPath = path.Join("/Workspace/Users", user.UserName, after)
	}
	rootPath, ok := resolveSiblingPath(rootPath, values, userValue)
	if !ok {
		return rootPath, false
	}
	values["workspace.root_path"] = rootPath
	statePath := rewriteSiblingPathPrefix(cmp.Or(loc.statePath, path.Join(rootPath, "state")))
	return resolveSiblingPath(statePath, values, userValue)
}

// Initialize normally rewrites these workspace prefixes before resolving path references. Sibling
// target paths are resolved separately, so normalize the two paths used here as well.
func rewriteSiblingPathPrefix(s string) string {
	for _, prefix := range []struct {
		from string
		to   string
	}{
		{from: "/Workspace/${workspace.root_path}", to: "${workspace.root_path}"},
		{from: "/Workspace${workspace.root_path}", to: "${workspace.root_path}"},
		{from: "/Workspace/${workspace.state_path}", to: "${workspace.state_path}"},
		{from: "/Workspace${workspace.state_path}", to: "${workspace.state_path}"},
	} {
		s = strings.ReplaceAll(s, prefix.from, prefix.to)
	}
	return s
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

	ctx, cancel := context.WithTimeout(ctx, siblingTargetsTimeout)
	defer cancel()
	w := b.WorkspaceClient(ctx)
	// A deployment created by this deploy has no sibling targets yet. If reading the existing list
	// at startup failed, leave it untouched rather than risk dropping targets that could not be read.
	stored := b.DeploymentBundle.StoredSiblingTargets
	if !created && !b.DeploymentBundle.SiblingTargetsRead {
		return
	}
	targets := dms.MergeSiblingTargets(stored, lookups)
	if slices.Equal(targets, stored) {
		return
	}
	if err := dms.UpdateSiblingTargets(ctx, w, deploymentID, targets); err != nil {
		log.Debugf(ctx, "Could not record sibling targets: %s", err)
	}
}
