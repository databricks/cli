// Package fixtures lists the fixtures that tests can subscribe to in test.toml (see README.md).
package fixtures

import (
	"github.com/databricks/cli/acceptance/fixtures/cli"
	"github.com/databricks/cli/acceptance/fixtures/fakeagent"
	"github.com/databricks/cli/acceptance/fixtures/linuxreleases"
	"github.com/databricks/cli/acceptance/fixtures/oldcli"
	"github.com/databricks/cli/acceptance/fixtures/ptytest"
	"github.com/databricks/cli/acceptance/fixtures/selection"
	"github.com/databricks/cli/acceptance/fixtures/selftest"
	"github.com/databricks/cli/acceptance/fixtures/wheel"
	"github.com/databricks/cli/acceptance/fixtures/yamlfmt"
	"github.com/databricks/cli/acceptance/internal"
)

// All maps the names that test.toml uses to the fixtures.
var All = map[string]internal.Fixture{
	"cli": cli.Fixture,
	// CLI version whose deployment state the current CLI must deploy on top of. Used by
	// acceptance/bundle/invariant/continue_293
	"cli_293": oldcli.Release("0.293.0", "CLI_293"),
	// Older CLI version that must ignore the feature flags in version 2 state and refuse
	// state that requires features it lacks. Used by acceptance/bundle/state/feature_flags
	"cli_1_8": oldcli.Release("1.8.0", "CLI_1_8"),
	// CLI version that predates the hashed_fields feature. Used by acceptance/bundle/hashing
	"cli_1_16_1":    oldcli.Release("1.16.1", "CLI_1_16_1"),
	"fakeagent":     fakeagent.Fixture,
	"linuxreleases": linuxreleases.Fixture,
	"ptytest":       ptytest.Fixture,
	"selection":     selection.Fixture,
	"selftest":      selftest.Fixture,
	"wheel":         wheel.Fixture,
	"yamlfmt":       yamlfmt.Fixture,
}
