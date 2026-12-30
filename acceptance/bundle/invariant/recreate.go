package invariant

import (
	"os"

	"github.com/stretchr/testify/require"
)

// Only the recreate suites use this file: invariant.go is code of every suite, and readConfig would
// make crashed.go code of the cloud suites too.

// ApplyRecreateMarkers applies the config's enabled RECREATE_TO markers to databricks.yml and
// returns how many it applied.
func ApplyRecreateMarkers(v Variant) int {
	t := v.T()
	raw := readConfig(v)
	markers, err := ParseMarkers(raw)
	require.NoError(t, err)
	recreate := RecreateMarkers(markers)
	if len(recreate) == 0 {
		return 0
	}
	config, err := ApplyMarkers(raw, recreate)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath(v), []byte(config), 0o600))
	return len(recreate)
}
