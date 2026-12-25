package configs

import (
	"slices"

	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.RegisterConfigHooks("volume.yml.tmpl", mainDefaultHooks)
}

// mainDefaultHooks create schema main.default, which the volume configs create their volumes in,
// on the local test server, which starts with no schemas. Every test workspace already has it.
var mainDefaultHooks = invariant.ConfigHooks{Init: mainDefaultInit}

func mainDefaultInit(v invariant.Variant) {
	if slices.Contains(v.Environ(), "CLOUD_ENV=") {
		v.MustCLI("schemas", "create", "default", "main", "-o", "json")
	}
}
