package ptyterm_test

import (
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/ptyterm"
)

// ptyterm.Session is a driver.Terminal, so a PTY program is driven by the same
// Driver as an in-process one. It reports the raw log's write errors. The
// assertions keep the two from drifting apart.
var (
	_ driver.Terminal       = (*ptyterm.Session)(nil)
	_ driver.RawLogReporter = (*ptyterm.Session)(nil)
)
