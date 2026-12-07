//go:build unix

package ptytermtest

import (
	"testing"

	"github.com/databricks/cli/libs/termemu/ptyterm"
)

func TestGoldenMatchesScreen(t *testing.T) {
	s := Start(t, []string{"/bin/sh", "-c", "echo first; echo second"}, ptyterm.Options{})
	snap := WaitFor(t, s, "second")

	Golden(t, "screen", snap)
}
