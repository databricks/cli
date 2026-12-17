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
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// 4: a Delete entry can carry the ID the plan found the resource at (renamed out of band), which an
// older CLI would ignore, deleting at the recorded ID instead.
const currentPlanVersion = 4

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
// a create and, if the resource has a backend delete operation, a delete.
type ActionCounts struct {
	Create    int
	Change    int
	Delete    int
	Unchanged int
}

// CountActions tallies the plan's actions by category. Order is irrelevant to a
// tally, so it iterates the plan map directly rather than the sorted GetActions.
func (p *Plan) CountActions() ActionCounts {
	var c ActionCounts
	for _, entry := range p.Plan {
		switch entry.Action {
		case Create:
			c.Create++
		case Update:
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
			if !entry.DeleteStateOnly {
				c.Delete++
			}
			c.Create++
		case Skip, Undefined:
			c.Unchanged++
		}
	}
	return c
}

// AppliedCounts reports completed operations, failed attempts, and resources
// removed from state without confirmed remote deletion.
type AppliedCounts struct {
	ActionCounts
	Failed  int
	Unbound int
}

// CountApplied tallies completed operations from deployDurations and failed attempts
// from Attempted. Entries Apply never reached count as neither applied nor failed;
// a failed recreate can still count its completed deletion. A completed delete counts
// as Unbound if its error was ignored, as Delete if Deleted is set, and otherwise as
// neither (the resource was already missing, or recovery could not attribute it).
func (p *Plan) CountApplied(deployDurations *sync.Map) AppliedCounts {
	return p.countApplied(deployDurations, false)
}

// CountAppliedTopLevelDeletes tallies destroy outcomes, excluding non-delete actions and child resources.
func (p *Plan) CountAppliedTopLevelDeletes(deployDurations *sync.Map) AppliedCounts {
	return p.countApplied(deployDurations, true)
}

func (p *Plan) countApplied(deployDurations *sync.Map, topLevelDeletesOnly bool) AppliedCounts {
	var c AppliedCounts
	for key, entry := range p.Plan {
		if topLevelDeletesOnly && (entry.Action != Delete || (Action{ResourceKey: key}).IsChildResource()) {
			continue
		}
		_, applied := deployDurations.Load(key)
		switch entry.Action {
		case Create:
			if applied {
				c.Create++
			} else if entry.Attempted {
				c.Failed++
			}
		case Update:
			switch {
			case applied && entry.StateOnly:
				// A re-key changes nothing in the backend.
				c.Unchanged++
			case applied:
				c.Change++
			case entry.Attempted:
				c.Failed++
			}
		case Delete:
			if entry.IsStateOnly() {
				continue
			}
			switch {
			case !applied && entry.Attempted:
				c.Failed++
			case applied && entry.Unbound:
				c.Unbound++
			case applied && entry.Deleted:
				c.Delete++
			}
		case Recreate:
			// The old resource can be gone even if creating its replacement failed.
			if entry.RecreateDeleted {
				c.Delete++
			}
			if applied {
				c.Create++
			} else if entry.Attempted {
				c.Failed++
			}
		case Skip, Undefined:
			c.Unchanged++
		}
	}
	return c
}

// HasAttempted reports whether Apply reached any plan entry, including skipped entries.
// It returns false for an empty plan or an error before graph processing begins.
func (p *Plan) HasAttempted() bool {
	for _, entry := range p.Plan {
		if entry.Attempted {
			return true
		}
	}
	return false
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
	if plan.PlanVersion != currentPlanVersion {
		return nil, fmt.Errorf("plan version mismatch: plan has version %d (generated with CLI %q), but current version is %d", plan.PlanVersion, plan.CLIVersion, currentPlanVersion)
	}

	// Initialize internal fields that are not serialized
	plan.lockmap = newLockmap()
	if plan.Plan == nil {
		plan.Plan = make(map[string]*PlanEntry)
	}
	return &plan, nil
}

type PlanEntry struct {
	// ID is set when the resource is at another ID than the one in state: a rename moved it there
	// (see findMoved, and findByInternalID and findInMovedParents for a Delete), or a parent renamed
	// in this plan moves it before it is recreated (see addParentMoves). Applying the entry
	// addresses the resource at ID.
	ID        string           `json:"id,omitempty"`
	DependsOn []DependsOnEntry `json:"depends_on,omitempty"`
	Action    ActionType       `json:"action,omitempty"`
	// ChangesID is set on an Update that may give the resource a new ID: one of its changes may (see
	// ChangeDesc.ChangesID), or the plan found it at another ID than the one in state (ID). Applying
	// it calls DoUpdateWithID, which returns the ID to record (for a rename that only changes case,
	// the backend can keep the old one), or only re-keys the state if StateOnly is also set.
	ChangesID bool `json:"changes_id,omitempty"`
	// Gone is set on Delete entries when planning did not find the resource remotely, or the state
	// entry has an empty ID (left by a recreate in an older CLI whose create step failed after the
	// delete). Applying such an entry only removes it from the state, without calling the delete
	// API, and approval prompts do not list it as a deletion unless WithParent is set.
	// A resource with an internal ID is not found when it is not at its recorded ID (another object
	// may be there), not found by findByInternalID (a search the user may not run finds nothing),
	// and not under a renamed parent (see findInMovedParents).
	Gone bool `json:"gone,omitempty"`
	// WithParent is set on a Gone Delete entry whose resource is inside a parent this plan deletes
	// at the new ID a rename out of band gave it (a volume in a renamed schema), but could not be
	// verified there by its internal ID. Applying it sends no delete for it, which could hit another
	// object under the guessed name, and only removes it from the state; the parent's delete
	// removes it with everything else in the parent. So approval prompts, lifecycle.prevent_destroy
	// and the counts treat it as a deletion. It holds the parent's resource key.
	WithParent string `json:"with_parent,omitempty"`
	// StateOnly marks an entry whose apply has no backend effect and only changes the state:
	//   - a Delete of a resource that implements no DoDelete. Like Gone, applying it only
	//     removes it from the state and it is excluded from destructive-action prompts,
	//     textual plan output and the deleted count — but unlike Gone it is a property of
	//     the resource type, not of the current remote state, so planning skips the remote
	//     read that Gone detection needs.
	//   - an Update that changes the ID (see ChangesID) only to follow a parent's rename (or a rename
	//     found by the plan):
	//     the backend already moved the resource, so applying it records the state under the
	//     ID IDFromState gives it. The textual plan shows it marked "(state only)" only with -v,
	//     and it is counted as unchanged.
	//   - an Update of an otherwise unchanged resource whose state lacks its internal ID (written by
	//     an older CLI, or by a migration that could not read the resource), or holds the one of an
	//     object since replaced at the same ID outside the bundle (only for an internal ID the plan
	//     does not use to find a renamed resource, such as a postgres project's uid): applying it
	//     records the ID from the remote state. It is likewise left out of the textual plan and
	//     counted as unchanged.
	//   - an Update of an otherwise unchanged resource whose depends_on changed: applying it records
	//     the edges and keeps the saved state. It is likewise left out of the textual plan and counted
	//     as unchanged.
	StateOnly   bool                     `json:"state_only,omitempty"`
	NewState    *structvar.StructVarJSON `json:"new_state,omitempty"`
	RemoteState any                      `json:"remote_state,omitempty"`
	Changes     Changes                  `json:"changes,omitempty"`

	// DeleteStateOnly excludes a recreate's delete from plan counts when its adapter has no
	// backend delete operation. The recreate still creates a resource and needs approval.
	DeleteStateOnly bool `json:"-"`

	// Attempted is set when Apply starts processing this entry. It is runtime-only,
	// and together with DeployDurations distinguishes failed attempts from operations
	// the graph never reached (e.g. a config error before the graph ran).
	Attempted bool `json:"-"`
	// Deleted marks a completed Delete as a countable deletion. Delete sets it once its
	// (possibly capped) wait finished, if the delete call succeeded (a retry may have found
	// the resource missing), or if it failed after more than one engine-visible attempt and
	// a read then confirmed the resource gone. The post-graph read also sets it when a
	// parent-managed resource is missing. A first-call missing result, or a confirmed-gone
	// read after a single attempt, completes the delete without setting it. SDK-internal
	// retries are opaque, so this is not strict causal attribution.
	Deleted bool `json:"-"`
	// RecreateDeleted records completion of a recreate's backend delete step, even if
	// creating the replacement subsequently fails.
	RecreateDeleted bool `json:"-"`
	// Unbound means a rejected Delete successfully removed state without confirmed remote deletion.
	Unbound bool `json:"-"`
	// UnboundByParent defers verification and reporting for parent-managed resources until
	// after the graph; strict missing clears both unbinding fields.
	UnboundByParent bool `json:"-"`
}

// IsStateOnly reports whether applying this entry has no backend effect and only changes the
// state: a delete of a resource already gone remotely (Gone) or without a delete operation, or a
// re-key (StateOnly). Such entries need no approval, and human output omits them, except for a
// re-key, which the textual plan shows with -v, marked "(state only)". A Gone
// entry with WithParent is not: its parent's delete removes it.
func (e *PlanEntry) IsStateOnly() bool {
	return (e.Gone || e.StateOnly) && e.WithParent == ""
}

// SendsNoDelete reports whether applying this Delete entry only removes it from the state, without
// calling the delete API: it is state-only, or its parent's delete removes it (WithParent).
func (e *PlanEntry) SendsNoDelete() bool {
	return e.Gone || e.StateOnly
}

// KeepsID reports whether the resource has the same ID after this entry is applied, so a
// reference to its ID can be resolved before deploy.
func (e *PlanEntry) KeepsID() bool {
	switch e.Action {
	case Create, Recreate, Delete:
		return false
	default:
		return !e.ChangesID
	}
}

type DependsOnEntry struct {
	Node  string `json:"node"`
	Label string `json:"label,omitempty"`
}

type Changes map[string]*ChangeDesc

type ChangeDesc struct {
	Action ActionType `json:"action"`
	// ChangesID is set on an Update of a field the resource's ID is made from (updatable_id_fields),
	// or that follows a parent's rename: applying it may give the resource a new ID.
	ChangesID bool   `json:"changes_id,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Old       any    `json:"old,omitempty"`
	New       any    `json:"new,omitempty"`
	Remote    any    `json:"remote,omitempty"`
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
	ReasonParentRenamed = "parent_renamed"

	// ReasonAuto: a field the CLI stamps on its own, such as deployment.version_id (set by the
	// configs/*.yml rules under the same name) or a first deployment.deployment_id.
	ReasonAuto = "auto"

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

// HasIDChange reports whether a change in c may give the resource a new ID (see ChangeDesc.ChangesID).
func (c *Changes) HasIDChange() bool {
	if c == nil {
		return false
	}
	for _, change := range *c {
		if change.ChangesID {
			return true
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

func (p *Plan) GetActions() []Action {
	actions := make([]Action, 0, len(p.Plan))
	for key, entry := range p.Plan {
		actions = append(actions, Action{
			ResourceKey: key,
			ActionType:  entry.Action,
			Gone:        entry.Gone,
			StateOnly:   entry.StateOnly,
			ChangesID:   entry.ChangesID,
			WithParent:  entry.WithParent != "",
		})
	}

	slices.SortFunc(actions, func(x, y Action) int {
		return cmp.Compare(x.ResourceKey, y.ResourceKey)
	})

	return actions
}

func (p *Plan) WriteLockEntry(resourceKey string) (*PlanEntry, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	if p.lockmap.TryLock(resourceKey) {
		return p.Plan[resourceKey], nil
	}

	return nil, fmt.Errorf("write lock: concurrent access to %q", resourceKey)
}

func (p *Plan) ReadLockEntry(resourceKey string) (*PlanEntry, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	if p.lockmap.TryRLock(resourceKey) {
		return p.Plan[resourceKey], nil
	}
	return nil, fmt.Errorf("read lock: concurrent access to %q", resourceKey)
}

func (p *Plan) WriteUnlockEntry(resourceKey string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.lockmap.Unlock(resourceKey)
}

func (p *Plan) ReadUnlockEntry(resourceKey string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.lockmap.RUnlock(resourceKey)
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
// It also errors for a WithParent delete whose parent is not in the closure, as the
// parent's delete is the only one that removes it.
func (p *Plan) FilterToSelected(_ context.Context, selected []string) error {
	before := len(p.Plan)

	resolved, err := ResolveSelectors(maps.Keys(p.Plan), selected)
	if err != nil {
		return err
	}

	// Only build reverse edges when at least one selected resource is being deleted,
	// since non-delete selections only follow forward DependsOn edges.
	var dependents map[string][]string
	for _, key := range resolved {
		if e, ok := p.Plan[key]; ok && e.Action == Delete {
			dependents = p.reverseEdges()
			break
		}
	}

	queue := make([]string, 0, len(selected))
	reachable := make(map[string]struct{}, len(selected))
	for _, key := range resolved {
		p.enqueueReachable(reachable, &queue, key)
		// Grants and permissions are modeled as separate plan nodes for internal
		// reasons, but the user cannot address them via --select. Pull them in as
		// part of the parent resource so selecting a resource applies its grants
		// and permissions too. The dependency edge runs sub-node → parent, so the
		// BFS below would never reach them from the parent otherwise.
		p.enqueueReachable(reachable, &queue, key+".grants")
		p.enqueueReachable(reachable, &queue, key+".permissions")
	}

	// BFS: deleted nodes pull in their dependents (also being deleted); deployed
	// nodes pull in their dependencies. Collect errors for live dependents of a
	// delete selection before returning, so the user sees all conflicts at once.
	var errs []string
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		if p.Plan[key].Action == Delete {
			for _, dependent := range dependents[key] {
				// Sub-nodes (grants/permissions, 4-part key) are not user-facing dependents
				// and never trigger the live-dependent error. If they are themselves being
				// deleted, they must be pulled in alongside their parent.
				if strings.Count(dependent, ".") >= 3 {
					if p.Plan[dependent].Action == Delete {
						p.enqueueReachable(reachable, &queue, dependent)
					}
					continue
				}
				if p.Plan[dependent].Action == Delete {
					// Dependent is also being deleted: pull it in.
					p.enqueueReachable(reachable, &queue, dependent)
				} else {
					// Dependent is live (still in config): deleting key would leave
					// it broken. Report a user-facing error with both names.
					deleted := strings.TrimPrefix(key, "resources.")
					live := strings.TrimPrefix(dependent, "resources.")
					errs = append(errs, fmt.Sprintf("cannot delete %s: %s still references it; remove the reference or also remove %s from the config", deleted, live, live))
				}
			}
		} else {
			for _, dep := range p.Plan[key].DependsOn {
				p.enqueueReachable(reachable, &queue, dep.Node)
			}
		}
	}
	for key := range reachable {
		// Only its parent's delete removes it, and that takes everything in the parent along: the
		// parent has to be in the selection already (named, or pulled in as a dependent).
		if parent := p.Plan[key].WithParent; p.Plan[key].Action == Delete && parent != "" {
			if _, ok := reachable[parent]; !ok {
				deleted := strings.TrimPrefix(key, "resources.")
				parentName := strings.TrimPrefix(parent, "resources.")
				errs = append(errs, fmt.Sprintf("cannot delete %s on its own: only deleting %s, which was renamed outside the bundle, removes it; also select %s", deleted, parentName, parentName))
			}
		}
	}
	if len(errs) > 0 {
		slices.Sort(errs)
		return errors.New(strings.Join(errs, "\n"))
	}

	for key := range p.Plan {
		if _, ok := reachable[key]; !ok {
			delete(p.Plan, key)
		}
	}

	// += because a saved plan, filtered at plan time, can be filtered again at deploy.
	p.NotSelected += before - len(p.Plan)
	return nil
}

// reverseEdges returns the reverse of the plan's DependsOn edges: for each node, the
// nodes that depend on it.
func (p *Plan) reverseEdges() map[string][]string {
	dependents := map[string][]string{}
	for key, entry := range p.Plan {
		for _, dep := range entry.DependsOn {
			dependents[dep.Node] = append(dependents[dep.Node], key)
		}
	}
	return dependents
}

// enqueueReachable marks key as reachable and appends it to queue, if key exists
// in the plan and has not been seen before. Missing or already-seen keys are ignored.
func (p *Plan) enqueueReachable(reachable map[string]struct{}, queue *[]string, key string) {
	if _, seen := reachable[key]; seen {
		return
	}
	if _, ok := p.Plan[key]; ok {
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
