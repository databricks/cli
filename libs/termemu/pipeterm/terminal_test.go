package pipeterm_test

import (
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/pipeterm"
)

// pipeterm.Session is a driver.Terminal, so an in-process program is driven by the
// same Driver as a PTY one. The assertion keeps the two from drifting apart.
var _ driver.Terminal = (*pipeterm.Session)(nil)
