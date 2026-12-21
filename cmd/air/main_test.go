package aircmd

import (
	"testing"

	"github.com/databricks/cli/internal/testutil/hostenv"
)

// runTestHelper runs the helper process that a test re-executes the test
// binary as, and exits; it returns when the binary is not one. A test file sets
// it in init.
var runTestHelper = func() {}

func TestMain(m *testing.M) {
	runTestHelper()
	// Hints spell the CLI as invoked; pin the name a PATH lookup prints.
	cliArg0 = "databricks"
	hostenv.UnsetSDKEnv()
	m.Run()
}
