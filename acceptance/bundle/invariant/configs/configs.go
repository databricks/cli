// Package configs registers the hooks of the invariant configs that need something done around
// their suites: a table their resources reference, an environment variable. Each file registers
// the hooks of the config it is named after (invariant.RegisterConfigHooks); a config without
// hooks needs no file.
package configs
