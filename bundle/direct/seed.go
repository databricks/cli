package direct

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

// seededUnit is a resource Seed created in the target, with the ID the target gave it.
type seededUnit struct {
	*DeploymentUnit
	id string
}

// SeedFailure is a resource of the source state that could not be created in the target.
type SeedFailure struct {
	Key string
	Err error
}

// SeedReport says what Seed created.
type SeedReport struct {
	// Seeded lists the keys of the resources created in the target, in creation order.
	Seeded []string

	// Failed lists the resources whose create failed. A resource whose create succeeded but
	// whose wait failed is in both lists: the target holds it, and its state is recorded.
	Failed []SeedFailure

	// IDs maps each ID of the source state to the ID the target gave the same object.
	IDs map[string]string
}

// Seed creates every resource of the source state in the workspace client talks to, and
// writes the resulting state to path.
//
// Each resource goes through its adapter's ordinary create, with its saved state as the
// configuration, so the workspace fills in its defaults as it would for a deploy. The saved
// state holds what was sent, not what the workspace holds, so it cannot stand in for the
// workspace's objects by itself.
//
// IDs the target hands out differ from the source's. Resources are created in dependency
// order, and every ID of an object created so far is replaced by the target's in the state
// of the resources that follow, so that a reference (a job's ID in its permissions, in a job
// run) points at the target's object. The state written to path carries the target's IDs;
// report.IDs records the translation.
//
// The state at path keeps the source's lineage and serial. Seed refuses a path that exists.
func Seed(ctx context.Context, client *databricks.WorkspaceClient, source dstate.Database, path string) (SeedReport, error) {
	report := SeedReport{IDs: map[string]string{}}

	if _, err := os.Stat(path); err == nil {
		return report, fmt.Errorf("%s exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return report, err
	}
	if _, err := os.Stat(path + ".wal"); err == nil {
		return report, fmt.Errorf("%s.wal exists", path)
	}

	var b DeploymentBundle
	if err := b.init(client); err != nil {
		return report, err
	}

	order, err := seedOrder(source.State)
	if err != nil {
		return report, err
	}

	// The WAL header takes serial+1: start one below so that the result carries the source's.
	b.StateDB.OpenWithData(path, dstate.NewDatabase(source.Lineage, source.Serial-1))
	if err := b.StateDB.UpgradeToWrite(); err != nil {
		return report, err
	}

	// Creates report progress of their own (a job run prints its URL and result); the caller
	// reports the seeding as a whole.
	ctx = cmdio.MockDiscard(ctx)

	created := map[string]*seededUnit{}
	sourceStates := map[string]any{}

	for _, key := range order {
		entry := source.State[key]

		// An entry without an ID is a resource a recreate deleted and did not create again: the
		// plan creates it, with or without the entry.
		if entry.ID == "" {
			continue
		}

		// A resource that cannot be created keeps its entry under its source ID, without its
		// secrets. The target has nothing there, so the plan creates it if the config still has
		// it and deletes it if not, as it would for a resource that is gone from the real
		// workspace. An entry that cannot be read cannot be redacted, and is left out.
		var redacted any
		fail := func(err error) {
			log.Warnf(ctx, "Seeding the fake workspace: %s: %s", key, err)
			report.Failed = append(report.Failed, SeedFailure{Key: key, Err: err})
			if redacted == nil || b.StateDB.GetResourceID(key) != "" || seedDropsOnFailure[config.GetResourceTypeFromKey(key)] {
				return
			}
			if err := b.StateDB.SaveState(ctx, key, entry.ID, redacted, entry.DependsOn); err != nil {
				log.Warnf(ctx, "Seeding the fake workspace: %s: keeping the source entry: %s", key, err)
			}
		}

		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			fail(err)
			continue
		}
		sourceState, err := parseState(adapter.StateType(), entry.State)
		if err != nil {
			fail(err)
			continue
		}
		sourceStates[key] = sourceState
		if kept, err := parseState(adapter.StateType(), entry.State); err == nil && zeroSensitiveFields(adapter, kept) == nil {
			redacted = kept
		}

		addDependencyFields(ctx, report.IDs, entry, created, sourceStates)

		newState, err := parseState(adapter.StateType(), replaceIDs(entry.State, report.IDs))
		if err != nil {
			fail(err)
			continue
		}
		// A deploy zeroes these before saving, but a bind saves them as they are. The target
		// must not receive a secret either way.
		if err := zeroSensitiveFields(adapter, newState); err != nil {
			fail(err)
			continue
		}

		unit := &DeploymentUnit{
			ResourceKey: key,
			Adapter:     adapter,
			DependsOn:   entry.DependsOn,
			MaxWait:     maxWaitUnset,
		}
		createErr := unit.Create(ctx, &b.StateDB, newState)
		newID := b.StateDB.GetResourceID(key)
		if newID != "" {
			created[key] = &seededUnit{DeploymentUnit: unit, id: newID}
			report.Seeded = append(report.Seeded, key)
			addID(report.IDs, entry.ID, newID)
			if adapter.HasInternalID() {
				oldInternal, err1 := adapter.InternalID(sourceState)
				newInternal, err2 := adapter.InternalID(newState)
				if err1 == nil && err2 == nil {
					addID(report.IDs, oldInternal, newInternal)
				}
			}
		}
		if createErr != nil {
			fail(createErr)
		}
	}

	if _, err := b.StateDB.Finalize(ctx); err != nil {
		return report, err
	}

	// A WAL without entries writes no file. The state of a seed that created nothing still
	// carries the source's lineage and serial.
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		data, err := json.Marshal(dstate.NewDatabase(source.Lineage, source.Serial))
		if err != nil {
			return report, err
		}
		return report, atomicfile.Write(path, data, 0o600, atomicfile.MkDir(0o700))
	}
	return report, nil
}

// seedDropsOnFailure are the resource types whose entry is left out when their create fails.
// Before planning, a check reads each of them that the state holds and fails the command
// when one is missing; without the entry the plan creates it instead. A deletion of such a
// resource from the config is then not planned.
var seedDropsOnFailure = map[string]bool{
	"dashboards":   true,
	"genie_agents": true,
}

// minTranslatedIDLength keeps short IDs out of the translation: replacing "1" would also
// replace a "1" that is data. IDs a workspace hands out are much longer.
const minTranslatedIDLength = 10

func addID(ids map[string]string, from, to string) {
	if len(from) < minTranslatedIDLength || to == "" || from == to {
		return
	}
	ids[from] = to
}

// addDependencyFields adds to ids the fields other than the ID that entry takes from the
// resources it depends on and that only the workspace knows, such as the numeric model_id
// in the permissions of a model whose ID is its name. The value in the target comes from
// the target's object, the value in the source from the last segment of a permissions
// object_id: the source's state does not hold the field.
//
// A field the dependency's state holds is left alone. It is what the deploy sent, so it is
// the same in both workspaces, while the target's object may hold it normalized (a UC name
// in lower case).
func addDependencyFields(ctx context.Context, ids map[string]string, entry dstate.ResourceEntry, created map[string]*seededUnit, sourceStates map[string]any) {
	for _, dep := range entry.DependsOn {
		field, ok := dependencyField(dep)
		if !ok || field == "id" {
			continue
		}
		parent := created[dep.Node]
		if parent == nil {
			continue
		}
		path, err := structpath.ParsePath(field)
		if err != nil {
			continue
		}
		if _, err := structaccess.Get(sourceStates[dep.Node], path); err == nil {
			continue
		}
		newValue, ok := readField(ctx, parent, path)
		if !ok {
			continue
		}
		addID(ids, permissionsObjectIDSuffix(entry.State), newValue)
	}
}

// dependencyField returns the field of a single reference "${<node>.<field>}" in dep's label.
func dependencyField(dep deployplan.DependsOnEntry) (string, bool) {
	ref, ok := strings.CutPrefix(dep.Label, "${"+dep.Node+".")
	if !ok {
		return "", false
	}
	return strings.CutSuffix(ref, "}")
}

// readField reads a field of a resource the target created, from the object the target holds.
func readField(ctx context.Context, unit *seededUnit, path *structpath.PathNode) (string, bool) {
	if err := unit.refreshRemoteState(ctx, unit.id); err != nil {
		return "", false
	}
	v, err := structaccess.Get(unit.RemoteState, path)
	if err != nil || v == nil {
		return "", false
	}
	s := fmt.Sprint(v)
	return s, s != ""
}

func permissionsObjectIDSuffix(raw json.RawMessage) string {
	var p struct {
		ObjectID string `json:"object_id"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return ""
	}
	i := strings.LastIndex(p.ObjectID, "/")
	if i < 0 {
		return ""
	}
	return p.ObjectID[i+1:]
}

// seedOrder returns the keys of state so that each comes after the keys it depends on.
// Dependencies that are not in state are ignored.
func seedOrder(state map[string]dstate.ResourceEntry) ([]string, error) {
	keys := slices.Sorted(maps.Keys(state))
	const (
		unvisited = iota
		visiting
		done
	)
	marks := make(map[string]int, len(keys))
	var order []string
	var visit func(key string) error
	visit = func(key string) error {
		switch marks[key] {
		case done:
			return nil
		case visiting:
			return fmt.Errorf("dependency cycle at %s", key)
		}
		marks[key] = visiting
		deps := make([]string, 0, len(state[key].DependsOn))
		for _, dep := range state[key].DependsOn {
			if _, ok := state[dep.Node]; ok {
				deps = append(deps, dep.Node)
			}
		}
		slices.Sort(deps)
		for _, dep := range deps {
			if err := visit(dep); err != nil {
				return err
			}
		}
		marks[key] = done
		order = append(order, key)
		return nil
	}
	for _, key := range keys {
		if err := visit(key); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// replaceIDs replaces every whole occurrence of a key of ids in raw by its value. An
// occurrence is whole when the characters around it cannot be part of an ID, so that one ID
// is not replaced inside a longer one.
func replaceIDs(raw json.RawMessage, ids map[string]string) json.RawMessage {
	if len(ids) == 0 {
		return raw
	}
	// Longest first: an ID that contains another is replaced as a whole.
	from := slices.Collect(maps.Keys(ids))
	slices.SortFunc(from, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a, b)
	})

	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); {
		matched := false
		if i == 0 || !isIDByte(raw[i-1]) {
			for _, id := range from {
				end := i + len(id)
				if end > len(raw) || string(raw[i:end]) != id {
					continue
				}
				if end < len(raw) && isIDByte(raw[end]) {
					continue
				}
				out = append(out, ids[id]...)
				i = end
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, raw[i])
			i++
		}
	}
	return out
}

func isIDByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}
