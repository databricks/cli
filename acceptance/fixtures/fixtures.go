// Package fixtures registers the fixtures that tests can subscribe to in test.toml (see
// README.md). Each package registers its own under the names test.toml uses; importing this
// one registers them all.
package fixtures

import (
	// Imported for the fixtures they register.
	_ "github.com/databricks/cli/acceptance/fixtures/cli"
	_ "github.com/databricks/cli/acceptance/fixtures/fakeagent"
	_ "github.com/databricks/cli/acceptance/fixtures/linuxreleases"
	_ "github.com/databricks/cli/acceptance/fixtures/oldcli"
	_ "github.com/databricks/cli/acceptance/fixtures/ptytest"
	_ "github.com/databricks/cli/acceptance/fixtures/sandboxcli"
	_ "github.com/databricks/cli/acceptance/fixtures/selection"
	_ "github.com/databricks/cli/acceptance/fixtures/selftest"
	_ "github.com/databricks/cli/acceptance/fixtures/wheel"
	_ "github.com/databricks/cli/acceptance/fixtures/yamlfmt"
)
