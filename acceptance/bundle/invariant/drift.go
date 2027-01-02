package invariant

import (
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
