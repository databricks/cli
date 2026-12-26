// Package drift changes the remote outside the bundle, one field-op marker step at a time (see
// invariant.Marker), and checks that the next deploy sees the change and restores the config.
//
// The out-of-band change is a deploy of the step's config whose state is then thrown away: the
// state from before it comes back with a higher serial, so the engine starts from a state that
// matches the config while the remote holds the step's values.
package drift

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("drift", run)
}

func run(v invariant.Variant) {
	t := v.T()
	configPath := filepath.Join(v.TmpDir(), "databricks.yml")
	statePath := filepath.Join(v.TmpDir(), ".databricks", "bundle", "default", "resources.json")
	raw, err := os.ReadFile(configPath)
	require.NoError(t, err)
	markers, err := invariant.ParseMarkers(string(raw))
	require.NoError(t, err)
	steps := invariant.MarkerSteps(markers)
	if len(steps) == 0 {
		t.Skip("the config has no enabled field-op marker")
	}

	v.MustCLI("bundle", "deploy")
	invariant.VerifyNoDrift(v)

	for _, step := range steps {
		where := fmt.Sprintf("after the remote got the markers on lines %v", markerLines(step))
		config, err := invariant.ApplyMarkers(string(raw), step)
		require.NoError(t, err)
		saved, err := os.ReadFile(statePath)
		require.NoError(t, err)

		require.NoError(t, os.WriteFile(configPath, []byte(config), 0o600))
		if !changesRemote(t, v.MustCLI("bundle", "plan", "-o", "json")) {
			// For example, a reference swapped for the literal it resolves to.
			require.NoError(t, os.WriteFile(configPath, raw, 0o600))
			continue
		}
		stdout, stderr, err := v.RunCLI("bundle", "deploy", "--auto-approve")
		require.NoErrorf(t, err, "out-of-band deploy of the markers on lines %v failed:\n%s%s", markerLines(step), stdout, stderr)

		require.NoError(t, os.WriteFile(statePath, bumpSerial(t, saved, statePath), 0o600))
		require.NoError(t, os.WriteFile(configPath, raw, 0o600))
		plan := v.MustCLI("bundle", "plan", "-o", "json")
		if slices.ContainsFunc(step, func(m invariant.Marker) bool { return m.Kind == "RECREATE_TO" }) {
			// The remote holds a new object with the step's value of a field in
			// recreate_on_changes: restoring the config's value means another recreate.
			require.NotContainsf(t, plan, `"action": "delete"`, "plan %s deletes:\n%s", where, plan)
		} else {
			invariant.VerifyChange(v, where)
		}
		require.Truef(t, changesRemote(t, plan), "plan %s changes no field:\n%s", where, plan)
		// --force: dashboards refuse to overwrite a remote modification without it.
		stdout, stderr, err = v.RunCLI("bundle", "deploy", "--auto-approve", "--force")
		require.NoErrorf(t, err, "deploy %s failed:\n%s%s", where, stdout, stderr)
		invariant.VerifyNoDriftAfter(v, where)
	}
}

// bumpSerial returns state with the serial of the current state file plus one, so that the
// deploy prefers it over the remote copy the out-of-band deploy pushed.
func bumpSerial(t require.TestingT, state []byte, currentPath string) []byte {
	current, err := os.ReadFile(currentPath)
	require.NoError(t, err)
	var cur struct {
		Serial int `json:"serial"`
	}
	require.NoError(t, json.Unmarshal(current, &cur))
	var m map[string]any
	require.NoError(t, json.Unmarshal(state, &m))
	m["serial"] = cur.Serial + 1
	out, err := json.Marshal(m)
	require.NoError(t, err)
	return out
}

// changesRemote reports whether a JSON plan creates, deletes or recreates a resource or updates
// one of its fields. An update without field changes only rewrites the state.
func changesRemote(t require.TestingT, raw string) bool {
	var p struct {
		Plan map[string]struct {
			Action  string `json:"action"`
			Changes map[string]struct {
				Action string `json:"action"`
			} `json:"changes"`
		} `json:"plan"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &p))
	for _, entry := range p.Plan {
		switch entry.Action {
		case "skip":
		case "update":
			for _, ch := range entry.Changes {
				if ch.Action != "skip" {
					return true
				}
			}
		default:
			return true
		}
	}
	return false
}

func markerLines(step []invariant.Marker) []int {
	var lines []int
	for _, m := range step {
		lines = append(lines, m.Line)
	}
	return lines
}
