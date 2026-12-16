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
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// currentPlanVersion is the version of plans this CLI writes. Version 4 plans have every sensitive value
// redacted, and only a CLI that restores them from the config can apply them; they also keep new_state for a
// skipped entry that still holds a reference, which apply resolves. Older CLIs refuse them.
const currentPlanVersion = 4

// oldestReadablePlanVersion is the oldest plan version still loaded. A version 3 plan may hold a sensitive
// value in plain text or as the redaction marker; apply replaces either with the value from the config. It has
// no skipped entry with new_state, and its references to skipped resources resolve from their remote state as
// before. Version 2 plans may hold the removed resize action.
const oldestReadablePlanVersion = 3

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
	// Keep numbers exact: InitForApply converts change values back to their field types, and a
	// float64 loses digits beyond 2^53.
	decoder.UseNumber()
	if err := decoder.Decode(&plan); err != nil {
		return nil, fmt.Errorf("parsing plan JSON: %w", err)
	}

	// Validate plan version
	if plan.PlanVersion < oldestReadablePlanVersion || plan.PlanVersion > currentPlanVersion {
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
	// ID is set when adopting a resource without owned state (including a pending observation),
	// or when it is at another ID: a rename moved it there (see findMoved), or a parent renamed
	// in this plan moves it before it is recreated (see addParentMoves). Applying the entry
	// addresses the resource at ID.
	ID        string           `json:"id,omitempty"`
	DependsOn []DependsOnEntry `json:"depends_on,omitempty"`
	Action    ActionType       `json:"action,omitempty"`
	// Import marks an update adopting the resource at its IDFromState ID when state has
	// no entry or only a pending observation from a failed adoption. A matching resource
	// uses a state-only update so apply records its adoption without a backend call.
	Import bool `json:"adopt,omitempty"`
	// ChangesID is set on an Update that may give the resource a new ID: one of its changes may (see
	// ChangeDesc.ChangesID), or the plan found it at another ID than the one in state (ID). Applying
	// it calls DoUpdateWithID, which returns the ID to record (for a rename that only changes case,
	// the backend can keep the old one), or only re-keys the state if StateOnly is also set.
	ChangesID bool `json:"changes_id,omitempty"`
	// Gone is set on Delete entries when the resource is no longer at its recorded ID: planning
	// confirmed it with a read, or found another object there (an internal ID that is not the
	// recorded one), or the state entry has an empty ID (left by a recreate in an older CLI
	// whose create step failed after the delete). Applying such an entry only
	// removes it from the state, without calling the delete API, and approval prompts do
	// not list it as a deletion.
	Gone bool `json:"gone,omitempty"`
	// OtherObject is set on a Gone Delete entry when another object holds its recorded ID. The
	// bundle's own may still exist under another name, so lifecycle.prevent_destroy still blocks
	// it. Destroy plans afresh, so this is not saved in a plan.
	OtherObject bool `json:"-"`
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
	//   - an Update adopting a resource that already matches the desired config.
	//   - an Update whose every applying change is one the workspace already has
	//     (ChangeDesc.StateOnly): applying it records those fields from the config.
	//   - set at apply, not plan: an Update or Recreate lowered to a skip once delayed references
	//     resolved to the deployed values. Applying it writes the saved state again with the
	//     current dependencies, and it is not reported as applied.
	//   - an Update of an otherwise unchanged resource that is still settling (see Settling).
	StateOnly bool `json:"state_only,omitempty"`
	// Settling marks a resource the plan found pending or failed (see dresources.ResourceStatus),
	// such as one whose create a killed deploy did not wait for. Applying an update, real or
	// state-only (which a skip of such a resource becomes), waits for it, and fails, failing its
	// dependents, if it settled in a failed state. On a Recreate it acts only if the deploy lowers
	// the entry. On a Create it marks an old resource the plan found being deleted: the create waits
	// until it is gone.
	Settling    bool                     `json:"settling,omitempty"`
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
	// RemoteValueRefs are the fields whose references planning resolved to a value a target holds
	// remotely in place of its configured one, because the target ignores changes to that field (an
	// experiment's tags). Such a value can make the resource be recreated after an upgrade, with no
	// configuration change (see RemoteValueRecreates).
	RemoteValueRefs []RemoteValueRef `json:"remote_value_refs,omitempty"`
}

// RemoteValueRef is a field of a resource whose reference resolved to the value Target holds remotely,
// directly or through a field of another resource that did.
type RemoteValueRef struct {
	Field  string `json:"field"`
	Ref    string `json:"ref"`
	Target string `json:"target"`
	// Template is the field's configured value when it is a string that holds more than the reference, with the
	// references that took a configured value substituted. A deployed value that no longer fits it means the
	// configuration changed the field.
	Template string `json:"template,omitempty"`
}

// RemoteValueRecreate is a resource the plan deletes and recreates because of a RemoteValueRef.
type RemoteValueRecreate struct {
	ResourceKey string
	RemoteValueRef
}

// RemoteValueRecreates returns the resources the plan recreates because a field that requires it took a
// value a target holds remotely in place of its configured one, sorted by resource key.
func (p *Plan) RemoteValueRecreates() []RemoteValueRecreate {
	var result []RemoteValueRecreate
	for resourceKey, entry := range p.Plan {
		if entry.Action != Recreate {
			continue
		}
		for _, ref := range entry.RemoteValueRefs {
			if recreatesField(entry.Changes, ref) {
				result = append(result, RemoteValueRecreate{ResourceKey: resourceKey, RemoteValueRef: ref})
			}
		}
	}
	slices.SortFunc(result, func(a, b RemoteValueRecreate) int {
		return cmp.Or(strings.Compare(a.ResourceKey, b.ResourceKey), strings.Compare(a.Field, b.Field), strings.Compare(a.Ref, b.Ref))
	})
	return result
}

// recreatesField reports whether a change at the ref's field, or at a path containing it or contained in it,
// recreates the resource, unless the field's configured value would recreate it too.
func recreatesField(c Changes, ref RemoteValueRef) bool {
	field := ref.Field
	for path, ch := range c {
		if ch.Action != Recreate {
			continue
		}
		if path == field {
			if reflect.DeepEqual(ch.Old, ch.New) {
				// The configured value is what was deployed: the field drifted remotely.
				continue
			}
			return fitsTemplate(ch.Old, ref.Template)
		}
		if isSubPath(field, path) {
			rel := field[len(path):]
			deployed, present, read := deployedSubField(ch.Old, rel)
			if !read {
				// The deployed value cannot be read (a key selector into a plan's JSON), so the recreate is flagged.
				return true
			}
			if !present {
				// The configuration added the block that holds the field, unless it is a list element whose key
				// the remote value may give (a materialization set member named after a tag).
				if endsInKeySelector(path) {
					return true
				}
				continue
			}
			if !fitsTemplate(deployed, ref.Template) {
				// The configuration changed the field.
				continue
			}
			if keepsValue(ch, rel) {
				// The field keeps its value: something else in the block recreates the resource.
				continue
			}
			return true
		}
		if isSubPath(path, field) {
			return true
		}
	}
	return false
}

// keepsValue reports whether the field at rel of the change's block has the same deployed and planned value.
// A field that cannot be read on either side (a key selector into a plan's JSON) does not count as kept.
func keepsValue(ch *ChangeDesc, rel string) bool {
	deployed, _, deployedRead := deployedSubField(ch.Old, rel)
	planned, _, plannedRead := deployedSubField(ch.New, rel)
	return deployedRead && plannedRead && reflect.DeepEqual(planned, deployed)
}

// deployedSubField reads the field at rel (".name", "[0].name") of a deployed value. It reports the field absent
// only when the value, or a map on the way, lacks it; when the value cannot be read (read is false) the field
// counts as present, so the recreate is still flagged.
func deployedSubField(deployed any, rel string) (value any, present, read bool) {
	if isNilValue(deployed) {
		return nil, false, true
	}
	path, err := structpath.ParsePath(strings.TrimPrefix(rel, "."))
	if err != nil {
		return nil, true, false
	}
	value, err = structaccess.Get(deployed, path)
	if _, notFound := errors.AsType[*structaccess.NotFoundError](err); notFound {
		return nil, false, true
	}
	if err != nil {
		return nil, true, false
	}
	return value, value != nil, true
}

func endsInKeySelector(path string) bool {
	node, err := structpath.ParsePath(path)
	if err != nil {
		return false
	}
	_, _, ok := node.KeyValue()
	return ok
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	kind := rv.Kind()
	return (kind == reflect.Pointer || kind == reflect.Map || kind == reflect.Slice || kind == reflect.Interface) && rv.IsNil()
}

// fitsTemplate reports whether the deployed value could come from template with some values for its
// references: then the configuration left the field as it was, and a value a reference took (an experiment tag
// edited out of band, or taken from the remote state after an upgrade) is what changes it. A field without a
// template is a whole reference and always fits.
func fitsTemplate(deployed any, template string) bool {
	if template == "" {
		return true
	}
	if deployed == nil {
		// A deployed empty string is omitted.
		deployed = ""
	}
	str, ok := deployed.(string)
	if !ok {
		return true
	}
	ref, ok := dynvar.NewRef(dyn.V(template))
	if !ok {
		return str == dynvar.Unescape(template)
	}
	// The literals between references must appear in order, the first at the start and the last at the end.
	var literals []string
	pos := 0
	for _, span := range ref.Spans {
		literals = append(literals, dynvar.Unescape(template[pos:span[0]]))
		pos = span[1]
	}
	first, last := literals[0], dynvar.Unescape(template[pos:])
	if len(str) < len(first)+len(last) || !strings.HasPrefix(str, first) || !strings.HasSuffix(str, last) {
		return false
	}
	rest := str[len(first) : len(str)-len(last)]
	for _, literal := range literals[1:] {
		i := strings.Index(rest, literal)
		if i < 0 {
			return false
		}
		rest = rest[i+len(literal):]
	}
	return true
}

func isSubPath(path, prefix string) bool {
	rest, ok := strings.CutPrefix(path, prefix)
	return ok && (strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "["))
}

// IsStateOnly reports whether applying this entry makes no backend call and only changes the
// state: a delete of a resource already gone remotely (Gone) or without a delete operation, or a
// re-key (StateOnly). Such entries need no approval, and human output omits them, except for a
// re-key, which the textual plan shows with -v, marked "(state only)".
func (e *PlanEntry) IsStateOnly() bool {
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
	// ReasonDetails says more about Reason where the planner knows more, such as which
	// cluster policy supplies a value skipped as ReasonSetByPolicy.
	ReasonDetails string `json:"reason_details,omitempty"`
	// StateOnly is set on an Update the backend already has, such as one a deploy applied but did
	// not record (ReasonRemoteAlreadySet): applying it only records it in the state.
	StateOnly bool `json:"state_only,omitempty"`
	Old       any  `json:"old,omitempty"`
	New       any  `json:"new,omitempty"`
	Remote    any  `json:"remote,omitempty"`
}

// CallsBackend reports whether applying the change calls the backend: an Update or Recreate that is
// not StateOnly.
func (c *ChangeDesc) CallsBackend() bool {
	return c.Action != Skip && !c.StateOnly
}

// Possible values for Reason field
const (
	ReasonBackendDefault   = "backend_default"
	ReasonAlias            = "alias"
	ReasonRemoteAlreadySet = "remote_already_set"
	// ReasonStartedOmitted: the config no longer sets lifecycle.started, which leaves the resource
	// as it is, so applying only records that in the state.
	ReasonStartedOmitted = "started_omitted"
	ReasonEmpty          = "empty"
	ReasonCustom         = "custom"
	// ReasonMissingInRemote: field is not present in RemoteType (write-only / input-only).
	// Remote always appears nil, so treat the absence as a no-op when there is no local change.
	ReasonMissingInRemote = "missing_in_remote"
	// ReasonRemoteAddition: the field is a remote-only addition (absent from config, present
	// in the remote) inside an object whose gate is set. The backend may extend such an object
	// beyond what the bundle declares, so the addition is not treated as drift. We do not
	// attribute the value to any particular source: on a cluster with a policy_id it is the
	// reason only when the value cannot be checked against the policy: the policy cannot be
	// read, its ID is an unresolved ${...} reference to something other than a bundle policy's
	// ID, or the field is libraries, which a policy lists outside its definition.
	ReasonRemoteAddition = "remote_addition"
	// ReasonSetByPolicy: a remote-only value inside a cluster spec that the spec's cluster
	// policy supplies: a "fixed" element, or a "defaultValue" one with
	// apply_policy_default_values set. ReasonDetails names the policy and the element kind:
	// "policy [fixed|default] [key=<name>] [id=<policy id>]", where the kind is left out when
	// the value's parts come from several kinds or from backend defaults, key is the policy's
	// name in the bundle when the bundle manages it, and id is left out while the spec's
	// policy_id is an unresolved reference, such as for a policy this deploy creates.
	ReasonSetByPolicy = "set_by_policy"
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

	// ReasonResolvedUnchanged: set at deploy, not plan. The field references a field of another
	// resource that was unknown at plan time, and it resolved to the value already deployed.
	ReasonResolvedUnchanged = "resolved_unchanged"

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
		if !change.CallsBackend() {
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
			if (*c)[field].CallsBackend() {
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

// IsStateOnly reports whether every change that is not a Skip is StateOnly, and at least one is.
func (c *Changes) IsStateOnly() bool {
	found := false
	for _, change := range *c {
		if change.CallsBackend() {
			return false
		}
		found = found || change.StateOnly
	}
	return found
}

// HasReason reports whether any change, actionable or not, has the given reason.
func (c *Changes) HasReason(reason string) bool {
	for _, change := range *c {
		if change.Reason == reason {
			return true
		}
	}
	return false
}

// HasOnlySingleReason reports whether every actionable change has the given reason. It also holds
// when no change is actionable.
func (c *Changes) HasOnlySingleReason(reason string) bool {
	for _, change := range *c {
		if change.CallsBackend() && change.Reason != reason {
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
			OtherObject: entry.OtherObject,
			StateOnly:   entry.StateOnly,
			ChangesID:   entry.ChangesID,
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
// dependencies (forward), a deleted one its dependents (reverse). A dependent that is
// itself deleted is removed together with it; a live one (still in config) is kept, not
// expanded, so that [Plan.CheckReferencesToDeleted], which runs on the filtered plan,
// reports its reference.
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

	// BFS: deleted nodes pull in their dependents, including the grants/permissions
	// sub-nodes of key itself; deployed nodes pull in their dependencies.
	//
	// A live dependent of a deleted node is kept only so that CheckReferencesToDeleted
	// reports its reference. It is not expanded through that edge: its other dependencies
	// are not part of this deletion, and the plan fails on it anyway. It is kept in a
	// separate set so that a selection that does reach it is still expanded, whatever
	// the order of the selectors.
	keptForReport := map[string]struct{}{}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		if p.Plan[key].Action == Delete {
			for _, dependent := range dependents[key] {
				if p.Plan[dependent].Action == Delete {
					p.enqueueReachable(reachable, &queue, dependent)
				} else {
					keptForReport[dependent] = struct{}{}
				}
			}
		} else {
			for _, dep := range p.Plan[key].DependsOn {
				p.enqueueReachable(reachable, &queue, dep.Node)
			}
		}
	}
	maps.Copy(reachable, keptForReport)

	for key := range p.Plan {
		if _, ok := reachable[key]; !ok {
			delete(p.Plan, key)
		}
	}

	// += because a saved plan, filtered at plan time, can be filtered again at deploy.
	p.NotSelected += before - len(p.Plan)
	return nil
}

// ReferenceToDeletedError reports that node, which stays deployed, references dep.Node,
// which was removed from the config and is planned for deletion.
func ReferenceToDeletedError(node string, dep DependsOnEntry) error {
	return fmt.Errorf("cannot plan %s: %s refers to %s, which was removed from the bundle configuration and is planned for deletion; remove the reference, remove %s too, or add %s back to the configuration", node, dep.Label, dep.Node, node, dep.Node)
}

// CheckReferencesToDeleted reports every reference from a resource that is not being
// deleted to one that is, in one error. Applying such a plan would delete the target, and
// then a changed referrer fails to resolve the reference, while an unchanged ("skip") one is
// never resolved, so the deploy reports success and the referrer keeps pointing at the deleted
// resource. Run it after FilterToSelected, so that a reference outside the selection does not
// block it.
func (p *Plan) CheckReferencesToDeleted() error {
	var errs []string
	for node, entry := range p.Plan {
		if entry.Action == Delete {
			continue
		}
		for _, dep := range entry.DependsOn {
			if target := p.Plan[dep.Node]; target != nil && target.Action == Delete {
				errs = append(errs, ReferenceToDeletedError(node, dep).Error())
			}
		}
	}
	return joinErrorMessages(errs)
}

// joinErrorMessages returns one error with the sorted, distinct messages on separate
// lines, or nil if there are none.
func joinErrorMessages(msgs []string) error {
	if len(msgs) == 0 {
		return nil
	}
	slices.Sort(msgs)
	return errors.New(strings.Join(slices.Compact(msgs), "\n"))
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
