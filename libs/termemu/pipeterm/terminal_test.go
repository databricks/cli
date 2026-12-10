package pipeterm_test

import (
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/pipeterm"
)

// pipeterm.Session is a driver.Terminal, so an in-process program is driven by the
// same Driver as a PTY one. It reports its frames at write boundaries. The
// assertions keep the two from drifting apart.
var (
	_ driver.Terminal         = (*pipeterm.Session)(nil)
	_ driver.BoundaryReporter = (*pipeterm.Session)(nil)
)
