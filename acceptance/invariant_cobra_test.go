// Clears cobra's global map of flag completion functions after each in-process CLI run, which
// otherwise keeps every command tree alive.

package acceptance_test

import (
	"sync"
	"testing"
	_ "unsafe" // for go:linkname

	"github.com/databricks/cli/cmd"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
)

// Cobra (v1.10.2, completions.go) keeps every RegisterFlagCompletionFunc in a package-level map
// keyed by *pflag.Flag and has no API to remove an entry. Each in-process cmd.New adds entries
// whose closures keep that whole command tree alive, so TestInvariant's thousands of CLI runs
// would retain hundreds of MB. Linking to the map is the only way to drop them.

//go:linkname cobraFlagCompletionFunctions github.com/spf13/cobra.flagCompletionFunctions
var cobraFlagCompletionFunctions map[*pflag.Flag]cobra.CompletionFunc

//go:linkname cobraFlagCompletionMutex github.com/spf13/cobra.flagCompletionMutex
var cobraFlagCompletionMutex *sync.RWMutex

// clearCobraFlagCompletions drops all registered flag completion functions. Only shell
// completion (the hidden __complete command) reads them, which in-process runs don't use.
func clearCobraFlagCompletions() {
	cobraFlagCompletionMutex.Lock()
	defer cobraFlagCompletionMutex.Unlock()
	clear(cobraFlagCompletionFunctions)
}

// TestClearCobraFlagCompletions checks that the linked map is the one cmd.New fills.
func TestClearCobraFlagCompletions(t *testing.T) {
	_ = cmd.New(t.Context())
	cobraFlagCompletionMutex.RLock()
	n := len(cobraFlagCompletionFunctions)
	cobraFlagCompletionMutex.RUnlock()
	assert.Positive(t, n)

	clearCobraFlagCompletions()
	assert.Empty(t, cobraFlagCompletionFunctions)
}
