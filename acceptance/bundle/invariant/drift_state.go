package invariant

import (
	"encoding/json"
	"os"

	"github.com/stretchr/testify/require"
)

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
