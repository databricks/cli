package invariant

import (
	"encoding/json"
	"os"
	"slices"

	"github.com/stretchr/testify/require"
)

// driftStep returns the config's first enabled field-op step without a "# RECREATE_TO:" marker,
// or nil: restoring a recreated remote is a recreate, which the drift combinations don't cover.
func driftStep(v Variant) []Marker {
	markers, err := ParseMarkers(readConfig(v))
	require.NoError(v.T(), err)
	for _, step := range MarkerSteps(markers) {
		if !slices.ContainsFunc(step, func(m Marker) bool { return m.Kind == "RECREATE_TO" }) {
			return step
		}
	}
	return nil
}

// DriftRemote changes the remote outside the bundle, as the drift suite does for one step: it
// deploys the config with step applied, then puts back the state from before with a higher serial,
// so the engine prefers it over the remote copy, and the config. The next deploy must restore the
// config. A step that changes nothing remote, such as a reference swapped for its value, fails.
func DriftRemote(v Variant, step []Marker) {
	t := v.T()
	raw := readConfig(v)
	changed, err := ApplyMarkers(raw, step)
	require.NoError(t, err)
	saved := readState(v)
	require.NoError(t, os.WriteFile(configPath(v), []byte(changed), 0o600))
	require.Truef(t, ChangesRemote(t, v.MustCLI("bundle", "plan", "-o", "json")), "the drift step changes nothing remote:\n%s", changed)
	v.MustCLI("bundle", "deploy", "--auto-approve")
	require.NoError(t, os.WriteFile(statePath(v), BumpSerial(t, saved, statePath(v)), 0o600))
	require.NoError(t, os.WriteFile(configPath(v), []byte(raw), 0o600))
	VerifyChange(v, "after the out-of-band change")
}

// BumpSerial returns state with the serial of the current state file plus one, so that the
// deploy prefers it over the remote copy an out-of-band deploy pushed. Everything else keeps its
// bytes: a deploy that skips a node records the node's state as the file has it.
func BumpSerial(t require.TestingT, state []byte, currentPath string) []byte {
	current, err := os.ReadFile(currentPath)
	require.NoError(t, err)
	var cur struct {
		Serial int `json:"serial"`
	}
	require.NoError(t, json.Unmarshal(current, &cur))
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(state, &m))
	serial, err := json.Marshal(cur.Serial + 1)
	require.NoError(t, err)
	m["serial"] = serial
	out, err := json.Marshal(m)
	require.NoError(t, err)
	return out
}

// ChangesRemote reports whether a JSON plan creates, deletes or recreates a resource or updates
// one of its fields. An update without field changes only rewrites the state.
func ChangesRemote(t require.TestingT, raw string) bool {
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
