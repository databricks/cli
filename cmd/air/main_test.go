package aircmd

import (
	"os"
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
	os.Exit(runWithTempCacheDir(m))
}

// runWithTempCacheDir points the local cache at a temp dir for the whole run, so
// tests that reach submitWorkload never read or write the user's launch-dir index.
func runWithTempCacheDir(m *testing.M) int {
	dir, err := os.MkdirTemp("", "air-test-cache-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	if err := os.Setenv("DATABRICKS_CACHE_DIR", dir); err != nil {
		panic(err)
	}
	return m.Run()
}
