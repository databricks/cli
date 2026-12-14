package deployplan

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

const currentPlanVersion = 2

type Plan struct {
	PlanVersion int    `json:"plan_version,omitempty"`
	CLIVersion  string `json:"cli_version,omitempty"`
	Lineage     string `json:"lineage,omitempty"`
	Serial      int    `json:"serial,omitempty"`

	// Features are the state feature flags this plan was built against, mirroring the state
	// file's own "features" field. The stamps above exist because of a feature being set, so
	// deploy --plan rejects a plan whose features differ from the target's (see process.go).
	Features map[string]struct{} `json:"features,omitempty"`

	Plan map[string]*PlanEntry `json:"plan,omitzero"`

	// NotSelected is the number of resources removed by FilterToSelected via the
	// --select flag. Serialized so the summary survives a deploy from a plan file
	// (--plan); used only for summary reporting.
	NotSelected int `json:"not_selected,omitempty"`

	mutex   sync.Mutex `json:"-"`
	lockmap lockmap    `json:"-"`
}

// ActionCounts summarizes a plan's actions by category. A recreate counts as
// both a create and a delete, matching how plan and deploy report changes.
type ActionCounts struct {
	Create    int
	Change    int
	Delete    int
	Unchanged int
}

// CountActions tallies the plan's actions by category. Order is irrelevant to a
// tally, so it iterates the plan map directly rather than the sorted GetActions.
func (plan *Plan) CountActions() ActionCounts {
	var c ActionCounts
	for _, entry := range plan.Plan {
		switch entry.Action {
		case Create:
			c.Create++
		case Update, UpdateWithID, Resize:
			if entry.StateOnly {
				// A re-key changes nothing in the backend.
				c.Unchanged++
				continue
			}
			c.Change++
		case Delete:
			// A state-only delete touches nothing in the backend and only drops the
			// state entry, so it is not a real action: leave it out of the tally
			// entirely rather than misreport it as deleted or unchanged. This matches
			// how `bundle destroy` counts its own deletions.
			if entry.IsStateOnly() {
				continue
			}
			c.Delete++
		case Recreate:
			// A recreate counts as both a delete and a create.
			c.Delete++
			c.Create++
		case Skip, Undefined:
			c.Unchanged++
		}
	}
	return c
}

// NewPlanDirect creates a new Plan for direct engine with plan_version set.
func NewPlanDirect() *Plan {
	return &Plan{
		PlanVersion: currentPlanVersion,
		CLIVersion:  build.GetInfo().Version,
		Plan:        make(map[string]*PlanEntry),
		lockmap:     newLockmap(),
	}
}

// LoadPlanFromFile reads a plan from a JSON file.
func LoadPlanFromFile(path string) (*Plan, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("reading plan file: %w", err)
	}
	defer file.Close()
	var plan Plan
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return nil, fmt.Errorf("parsing plan JSON: %w", err)
	}

	// Validate plan version
	if plan.PlanVersion != currentPlanVersion && plan.PlanVersion != 3 {
		return nil, fmt.Errorf("plan version mismatch: plan has version %d (generated with CLI %q), but current version is %d", plan.PlanVersion, plan.CLIVersion, currentPlanVersion)
	}

	// Initialize internal fields that are not serialized
	plan.lockmap = newLockmap()
	if plan.Plan == nil {
		plan.Plan = make(map[string]*PlanEntry)
	}
	if err := plan.ValidateDependencies(); err != nil {
		return nil, err
	}
	return &plan, nil
}

type PlanEntry struct {
	// ID is set when the resource is at another ID than the one in state: a rename moved it there
	// (see findMoved), or a parent renamed in this plan moves it before it is recreated (see
	// addParentMoves). Applying the entry addresses the resource at ID.
	ID        string           `json:"id,omitempty"`
	DependsOn []DependsOnEntry `json:"depends_on,omitempty"`
	Action    ActionType       `json:"action,omitempty"`
	// Gone is set on Delete entries when the resource no longer exists remotely: planning
	// confirmed it with a read, or the state entry has an empty ID (left by a recreate in
	// an older CLI whose create step failed after the delete). Applying such an entry only
	// removes it from the state, without calling the delete API, and approval prompts do
	// not list it as a deletion.
	Gone bool `json:"gone,omitempty"`
	// StateOnly marks an entry whose apply has no backend effect and only changes the state:
	//   - a Delete of a resource that implements no DoDelete. Like Gone, applying it only
	//     removes it from the state and it is excluded from destructive-action prompts,
	//     textual plan output and the deleted count — but unlike Gone it is a property of
	//     the resource type, not of the current remote state, so planning skips the remote
	//     read that Gone detection needs.
	//   - an UpdateWithID that only follows a parent's rename (or a rename found by the plan):
	//     the backend already moved the resource, so applying it records the state under the
	//     ID IDFromState gives it. It is left out of the textual plan and counted as unchanged.
	//   - an Update of an otherwise unchanged resource whose state lacks its internal ID (written by
	//     an older CLI, or by a migration that could not read the resource), or holds the one of an
	//     object since replaced at the same ID outside the bundle (only for an internal ID the plan
	//     does not use to find a renamed resource, such as a postgres project's uid): applying it
	//     records the ID from the remote state. It is likewise left out of the textual plan and
	//     counted as unchanged.
	StateOnly   bool                     `json:"state_only,omitempty"`
	NewState    *structvar.StructVarJSON `json:"new_state,omitempty"`
	RemoteState any                      `json:"remote_state,omitempty"`
	Changes     Changes                  `json:"changes,omitempty"`
}

// IsStateOnly reports whether applying this entry makes no backend call and only changes the
// state: a delete of a resource already gone remotely (Gone) or without a delete operation, or a
// re-key (StateOnly). Such entries are omitted from human output and need no approval.
func (e *PlanEntry) IsStateOnly() bool {
	return e.Gone || e.StateOnly
}

type DependsOnEntry struct {
	Node  string `json:"node"`
	Label string `json:"label,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

const ParentDependencyPrefix = "parent:"

const FormerParentDependencyKind = "former_parent"

func PersistentDependencies(dependencies []DependsOnEntry) []DependsOnEntry {
	result := make([]DependsOnEntry, 0, len(dependencies))
	for _, dependency := range dependencies {
		if dependency.Kind != FormerParentDependencyKind {
			result = append(result, dependency)
		}
	}
	return result
}

func ValidatePersistentDependencies(dependencies []DependsOnEntry) error {
	for _, dependency := range dependencies {
		if dependency.Kind != "" {
			return fmt.Errorf("persistent state contains unsupported dependency kind %q", dependency.Kind)
		}
	}
	return nil
}

func (plan *Plan) SetFreshVersion() {
	plan.PlanVersion = currentPlanVersion
	for _, entry := range plan.Plan {
		for _, dependency := range entry.DependsOn {
			if dependency.Kind == FormerParentDependencyKind {
				plan.PlanVersion = 3
				return
			}
		}
	}
}

func (plan *Plan) ValidateDependencies() error {
	if plan.PlanVersion != currentPlanVersion && plan.PlanVersion != 3 {
		return fmt.Errorf("unsupported plan version %d", plan.PlanVersion)
	}
	graph := dagrun.NewGraph()
	for key := range plan.Plan {
		graph.AddNode(key)
	}
	for key, entry := range plan.Plan {
		if entry == nil {
			return fmt.Errorf("invalid empty plan entry %q", key)
		}
		for _, dependency := range entry.DependsOn {
			if dependency.Kind == "" {
				if _, exists := plan.Plan[dependency.Node]; exists {
					if entry.Action == Delete {
						graph.AddDirectedEdge(key, dependency.Node, dependency.Label)
					} else {
						graph.AddDirectedEdge(dependency.Node, key, dependency.Label)
					}
				} else if entry.Action != Delete {
					return fmt.Errorf("%s: missing dependency %q", key, dependency.Node)
				}
				continue
			}
			if dependency.Kind != FormerParentDependencyKind {
				return fmt.Errorf("%s: unsupported dependency kind %q", key, dependency.Kind)
			}
			parent, exists := plan.Plan[dependency.Node]
			field, valid := strings.CutPrefix(dependency.Label, ParentDependencyPrefix)
			if plan.PlanVersion != 3 || !exists || parent == nil || dependency.Node == key || !valid || field == "" {
				return fmt.Errorf("%s: invalid former parent dependency %q", key, dependency.Node)
			}
			if entry.Action != Create && entry.Action != Recreate {
				return fmt.Errorf("%s: invalid action %q for former parent dependency", key, entry.Action)
			}
			if _, err := structpath.ParsePath(field); err != nil {
				return fmt.Errorf("%s: invalid former parent field %q: %w", key, field, err)
			}
			if entry.NewState == nil {
				return fmt.Errorf("%s: former parent dependency has no desired state", key)
			}
			switch parent.Action {
			case Skip, Update, UpdateWithID, Create, Recreate, Delete:
			default:
				return fmt.Errorf("%s: invalid former parent action %q", key, parent.Action)
			}
			graph.AddDirectedEdge(key, dependency.Node, dependency.Label)
		}
	}
	return graph.DetectCycle()
}

type Changes map[string]*ChangeDesc

type ChangeDesc struct {
	Action ActionType `json:"action"`
	Reason string     `json:"reason,omitempty"`
	Old    any        `json:"old,omitempty"`
	New    any        `json:"new,omitempty"`
	Remote any        `json:"remote,omitempty"`
}

// Possible values for Reason field
const (
	ReasonBackendDefault   = "backend_default"
	ReasonAlias            = "alias"
	ReasonRemoteAlreadySet = "remote_already_set"
	ReasonEmpty            = "empty"
	ReasonCustom           = "custom"
	// ReasonMissingInRemote: field is not present in RemoteType (write-only / input-only).
	// Remote always appears nil, so treat the absence as a no-op when there is no local change.
	ReasonMissingInRemote = "missing_in_remote"
	// ReasonRemoteAddition: the field is a remote-only addition (absent from config, present
	// in the remote) inside an object whose gate is set (e.g. a cluster with a policy_id). The
	// backend may extend such an object beyond what the bundle declares, so the addition is not
	// treated as drift. We do not attribute the value to any particular source.
	ReasonRemoteAddition = "remote_addition"
	// ReasonImmutableBackendValue: an immutable (recreate_on_changes) field the config never
	// set but the backend populated (old and new nil, remote set). It is left in place rather
	// than recreated - the user does not manage it and the value cannot be changed anyway.
	ReasonImmutableBackendValue = "immutable_backend_value"
	// ReasonUnmanaged: the config does not declare the field at all, so the bundle does not manage
	// it and whatever the remote reports is not drift (e.g. cluster libraries without a libraries
	// section, where job runs install their task libraries cluster-wide).
	ReasonUnmanaged = "unmanaged"
	// ReasonInternalID: the resource's internal ID field (see ResourceLifecycleConfig.InternalIDField),
	// which config never sets.
	ReasonInternalID = "internal_id"

	// ReasonParentRenamed: an ID field that references the name of a parent being renamed in
	// place. The backend moves the resource along with its parent, so it is re-keyed rather
	// than recreated.
	ReasonParentRenamed   = "parent_renamed"
	ReasonParentRecreated = "parent_recreated"

	// Special reason that results in removing this change from the plan
	ReasonDrop = "!drop"
)

// HasChange checks if there are any actionable changes for fields with the given prefix.
// Suppressed changes (Action == Skip) are ignored, matching HasChangeExcept.
// This function is path-aware and correctly handles path component boundaries.
// For example:
//   - HasChange for path "a" matches "a" and "a.b" but not "aa"
//   - HasChange for path "config" matches "config" and "config.name" but not "configuration"
func (c *Changes) HasChange(fieldPath *structpath.PathNode) bool {
	if c == nil {
		return false
	}

	for field, change := range *c {
		if change.Action == Skip {
			continue
		}
		fieldNode, err := structpath.ParsePath(field)
		if err != nil {
			continue
		}
		if fieldNode.HasPrefix(fieldPath) {
			return true
		}
	}

	return false
}

// HasChangeExcept checks if there are any changes for fields with the given prefixes.
func (c *Changes) HasChangeExcept(prefixes ...string) bool {
	if c == nil {
		return false
	}
	for field := range *c {
		if !slices.Contains(prefixes, field) {
			if (*c)[field].Action != Skip {
				return true
			}
		}
	}
	return false
}

// HasOnlySingleReason reports whether every actionable change has the given reason. It also holds
// when no change is actionable.
func (c *Changes) HasOnlySingleReason(reason string) bool {
	for _, change := range *c {
		if change.Action != Skip && change.Reason != reason {
			return false
		}
	}
	return true
}

func (plan *Plan) GetActions() []Action {
	actions := make([]Action, 0, len(plan.Plan))
	for key, entry := range plan.Plan {
		actions = append(actions, Action{
			ResourceKey: key,
			ActionType:  entry.Action,
			Gone:        entry.Gone,
			StateOnly:   entry.StateOnly,
		})
	}

	slices.SortFunc(actions, func(x, y Action) int {
		return cmp.Compare(x.ResourceKey, y.ResourceKey)
	})

	return actions
}

func (plan *Plan) WriteLockEntry(resourceKey string) (*PlanEntry, error) {
	plan.mutex.Lock()
	defer plan.mutex.Unlock()

	if plan.lockmap.TryLock(resourceKey) {
		return plan.Plan[resourceKey], nil
	}

	return nil, fmt.Errorf("write lock: concurrent access to %q", resourceKey)
}

func (plan *Plan) ReadLockEntry(resourceKey string) (*PlanEntry, error) {
	plan.mutex.Lock()
	defer plan.mutex.Unlock()

	if plan.lockmap.TryRLock(resourceKey) {
		return plan.Plan[resourceKey], nil
	}
	return nil, fmt.Errorf("read lock: concurrent access to %q", resourceKey)
}

func (plan *Plan) WriteUnlockEntry(resourceKey string) {
	plan.mutex.Lock()
	defer plan.mutex.Unlock()
	plan.lockmap.Unlock(resourceKey)
}

func (plan *Plan) ReadUnlockEntry(resourceKey string) {
	plan.mutex.Lock()
	defer plan.mutex.Unlock()
	plan.lockmap.RUnlock(resourceKey)
}

// ResolveSelectors maps each --select selector to its plan keys ("resources.type.name")
// against resourceKeys of that same form. A selector is a qualified "type.name", an
// unqualified "name", or a pattern containing "*" (see matchSelectorPattern); it errors
// on no match or, when an unqualified name, more than one. A selector containing "*" is
// always a pattern, whatever keys exist: "*" matches a literal "*" in a key like any
// other character, so "jobs.*" selects every job, one keyed "*" included. Each plan key
// is returned once, in the order of the first selector that selects it.
// Duplicate resourceKeys (a resource present in both config and state) collapse, so an
// unqualified selector is never falsely ambiguous against itself.
func ResolveSelectors(resourceKeys iter.Seq[string], selectors []string) ([]string, error) {
	// Index top-level resource keys by name and as qualified "type.name". Keys look like
	// "resources.<type>.<name>" (names have no dots, see Action.IsChildResource), so
	// sub-nodes (4 parts: grants/permissions) are skipped as not --select-addressable.
	byName := map[string][]string{}
	known := map[string]struct{}{}
	for key := range resourceKeys {
		parts := strings.Split(key, ".")
		if len(parts) != 3 || parts[0] != "resources" {
			continue
		}
		typeName, name := parts[1], parts[2]
		// Internal resource types (e.g. internal_immutable_snapshots) are not user-
		// addressable; skip them so they neither resolve a selector nor make an
		// unqualified one ambiguous (nor leak an internal type into the error).
		if strings.HasPrefix(typeName, "internal_") {
			continue
		}
		qualified := typeName + "." + name
		if _, alreadySeen := known[qualified]; !alreadySeen {
			known[qualified] = struct{}{}
			byName[name] = append(byName[name], qualified)
		}
	}

	resolved := make([]string, 0, len(selectors))
	seen := map[string]bool{}
	for _, s := range selectors {
		var matches []string
		if strings.Contains(s, "*") {
			for qualified := range known {
				if matchSelectorPattern(s, qualified) {
					matches = append(matches, qualified)
				}
			}
			if len(matches) == 0 {
				return nil, fmt.Errorf("no resources match %s", s)
			}
			slices.Sort(matches)
		} else if strings.Contains(s, ".") {
			if _, ok := known[s]; !ok {
				return nil, fmt.Errorf("no such resource: %s", s)
			}
			matches = []string{s}
		} else {
			matches = byName[s]
			if len(matches) == 0 {
				return nil, fmt.Errorf("no such resource: %s", s)
			}
			if len(matches) > 1 {
				slices.Sort(matches)
				return nil, fmt.Errorf("ambiguous resource: %s (can resolve to %s); use a qualified name to disambiguate", s, strings.Join(matches, ", "))
			}
		}
		for _, qualified := range matches {
			if !seen[qualified] {
				seen[qualified] = true
				resolved = append(resolved, "resources."+qualified)
			}
		}
	}
	return resolved, nil
}

// matchSelectorPattern reports whether a --select pattern matches a qualified
// "type.name". "*" matches any run of characters within a type or a name, never the
// "." between them. A pattern with a dot is matched against "type.name" (e.g. "jobs.*",
// "jobs.etl_*", "*.etl_*"); one without a dot against the name alone, across all
// types (e.g. "etl_*" matches both jobs.etl_daily and pipelines.etl_raw).
func matchSelectorPattern(pattern, qualified string) bool {
	typePattern, namePattern, qualifiedPattern := strings.Cut(pattern, ".")
	typeName, name, _ := strings.Cut(qualified, ".")
	if !qualifiedPattern {
		return matchStar(pattern, name)
	}
	return matchStar(typePattern, typeName) && matchStar(namePattern, name)
}

// matchStar reports whether s matches pattern, where "*" matches any run of
// characters (including none) and every other character matches itself.
func matchStar(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	first, last := parts[0], parts[len(parts)-1]
	if len(s) < len(first)+len(last) || !strings.HasPrefix(s, first) || !strings.HasSuffix(s, last) {
		return false
	}
	// Leftmost match of each middle part is optimal: it leaves the most room for the rest.
	rest := s[len(first) : len(s)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, part)
		if i < 0 {
			return false
		}
		rest = rest[i+len(part):]
	}
	return true
}

// FilterToSelected reduces the plan to the resources named in selected (resolved via
// ResolveSelectors) plus the others that must change with them. The closure follows
// edges by action, like the apply graph (makeGraph): a deployed resource pulls in its
// dependencies (forward), a deleted one its dependents (reverse) so they are removed
// together. A delete selection errors if a live resource (not itself being deleted)
// still references the resource to be deleted; removing it would break the live resource.
func (plan *Plan) FilterToSelected(_ context.Context, selected []string) error {
	before := len(plan.Plan)

	resolved, err := ResolveSelectors(maps.Keys(plan.Plan), selected)
	if err != nil {
		return err
	}

	dependents := plan.reverseEdges()

	queue := make([]string, 0, len(selected))
	reachable := make(map[string]struct{}, len(selected))
	for _, key := range resolved {
		plan.enqueueReachable(reachable, &queue, key)
		// Grants and permissions are modeled as separate plan nodes for internal
		// reasons, but the user cannot address them via --select. Pull them in as
		// part of the parent resource so selecting a resource applies its grants
		// and permissions too. The dependency edge runs sub-node → parent, so the
		// BFS below would never reach them from the parent otherwise.
		plan.enqueueReachable(reachable, &queue, key+".grants")
		plan.enqueueReachable(reachable, &queue, key+".permissions")
	}

	// BFS: deleted nodes pull in their dependents (also being deleted); deployed
	// nodes pull in their dependencies. Collect errors for live dependents of a
	// delete selection before returning, so the user sees all conflicts at once.
	var errs []string
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		if plan.Plan[key].Action == Recreate || plan.Plan[key].Action == Create {
			plan.enqueueReachable(reachable, &queue, key+".grants")
			plan.enqueueReachable(reachable, &queue, key+".permissions")
			for _, dependent := range dependents[key] {
				for _, dep := range plan.Plan[dependent].DependsOn {
					if dep.Node == key && strings.HasPrefix(dep.Label, ParentDependencyPrefix) {
						plan.enqueueReachable(reachable, &queue, dependent)
						plan.enqueueReachable(reachable, &queue, dependent+".grants")
						plan.enqueueReachable(reachable, &queue, dependent+".permissions")
					}
				}
			}
		}
		if plan.Plan[key].Action == Delete {
			for _, dependent := range dependents[key] {
				// Sub-nodes (grants/permissions, 4-part key) are not user-facing dependents
				// and never trigger the live-dependent error. If they are themselves being
				// deleted, they must be pulled in alongside their parent.
				if strings.Count(dependent, ".") >= 3 {
					if plan.Plan[dependent].Action == Delete {
						plan.enqueueReachable(reachable, &queue, dependent)
					}
					continue
				}
				if plan.Plan[dependent].Action == Delete {
					// Dependent is also being deleted: pull it in.
					plan.enqueueReachable(reachable, &queue, dependent)
				} else {
					// Dependent is live (still in config): deleting key would leave
					// it broken. Report a user-facing error with both names.
					deleted := strings.TrimPrefix(key, "resources.")
					live := strings.TrimPrefix(dependent, "resources.")
					if slices.ContainsFunc(plan.Plan[dependent].DependsOn, func(dep DependsOnEntry) bool {
						return dep.Node == key && dep.Kind == FormerParentDependencyKind
					}) {
						if _, selected := reachable[dependent]; !selected {
							errs = append(errs, fmt.Sprintf("cannot delete %s: %s is still deployed in it; also select %s to move it", deleted, live, live))
						}
					} else {
						errs = append(errs, fmt.Sprintf("cannot delete %s: %s still references it; remove the reference or also remove %s from the config", deleted, live, live))
					}
				}
			}
		} else {
			for _, dep := range plan.Plan[key].DependsOn {
				if dep.Kind == FormerParentDependencyKind {
					continue
				}
				if parent := plan.Plan[dep.Node]; parent != nil && parent.Action == Delete && strings.HasPrefix(dep.Label, ParentDependencyPrefix) {
					continue
				}
				plan.enqueueReachable(reachable, &queue, dep.Node)
			}
		}
	}
	if len(errs) > 0 {
		slices.Sort(errs)
		return errors.New(strings.Join(errs, "\n"))
	}

	for key := range plan.Plan {
		if _, ok := reachable[key]; !ok {
			delete(plan.Plan, key)
		}
	}
	for _, entry := range plan.Plan {
		entry.DependsOn = slices.DeleteFunc(entry.DependsOn, func(dep DependsOnEntry) bool {
			return strings.HasPrefix(dep.Label, ParentDependencyPrefix) && plan.Plan[dep.Node] == nil
		})
	}

	plan.NotSelected = before - len(plan.Plan)
	return nil
}

// reverseEdges returns the reverse of the plan's DependsOn edges: for each node, the
// nodes that depend on it.
func (plan *Plan) reverseEdges() map[string][]string {
	dependents := map[string][]string{}
	for key, entry := range plan.Plan {
		for _, dep := range entry.DependsOn {
			dependents[dep.Node] = append(dependents[dep.Node], key)
		}
	}
	return dependents
}

// enqueueReachable marks key as reachable and appends it to queue, if key exists
// in the plan and has not been seen before. Missing or already-seen keys are ignored.
func (plan *Plan) enqueueReachable(reachable map[string]struct{}, queue *[]string, key string) {
	if _, seen := reachable[key]; seen {
		return
	}
	if _, ok := plan.Plan[key]; ok {
		reachable[key] = struct{}{}
		*queue = append(*queue, key)
	}
}

type lockmap struct {
	state map[string]int
}

func newLockmap() lockmap {
	return lockmap{
		state: make(map[string]int),
	}
}

func (p *lockmap) TryLock(resourceKey string) bool {
	if p.state[resourceKey] == 0 {
		p.state[resourceKey] = -1
		return true
	}
	return false
}

func (p *lockmap) Unlock(resourceKey string) {
	if p.state[resourceKey] == -1 {
		p.state[resourceKey] = 0
	}
}

func (p *lockmap) TryRLock(resourceKey string) bool {
	if p.state[resourceKey] >= 0 {
		p.state[resourceKey] += 1
		return true
	}
	return false
}

func (p *lockmap) RUnlock(resourceKey string) {
	if p.state[resourceKey] > 0 {
		p.state[resourceKey] -= 1
	}
}
