package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"

	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
)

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
		return report, fmt.Errorf("seeding: %s exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return report, err
	}
	if _, err := os.Stat(path + ".wal"); err == nil {
		return report, fmt.Errorf("seeding: %s.wal exists", path)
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

	for _, key := range order {
		entry := source.State[key]
		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			report.Failed = append(report.Failed, SeedFailure{Key: key, Err: err})
			continue
		}

		raw := replaceIDs(entry.State, report.IDs)
		sourceState, err := parseState(adapter.StateType(), entry.State)
		if err != nil {
			report.Failed = append(report.Failed, SeedFailure{Key: key, Err: err})
			continue
		}
		newState, err := parseState(adapter.StateType(), raw)
		if err != nil {
			report.Failed = append(report.Failed, SeedFailure{Key: key, Err: err})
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
			log.Warnf(ctx, "Seeding %s: %s", key, createErr)
			report.Failed = append(report.Failed, SeedFailure{Key: key, Err: createErr})
		}
	}

	_, err = b.StateDB.Finalize(ctx)
	return report, err
}

func addID(ids map[string]string, from, to string) {
	if from == "" || to == "" || from == to {
		return
	}
	ids[from] = to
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
			return fmt.Errorf("seeding: dependency cycle at %s", key)
		}
		marks[key] = visiting
		deps := make([]string, 0, len(state[key].DependsOn))
		for _, dep := range state[key].DependsOn {
			if _, ok := state[dep.Node]; ok {
				deps = append(deps, dep.Node)
			}
		}
		sort.Strings(deps)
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
	sort.Slice(from, func(i, j int) bool {
		if len(from[i]) != len(from[j]) {
			return len(from[i]) > len(from[j])
		}
		return from[i] < from[j]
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
