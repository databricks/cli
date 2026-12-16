package aitools

import (
	"context"
	"os"
	"testing"

	"github.com/databricks/cli/internal/testutil/hostenv"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/skills"
)

// runTestHelper runs the helper process that a test re-executes the test
// binary as, and exits; it returns when the binary is not one. A test file sets
// it in init. It runs before Isolate, which would reset the environment that
// the test gave the helper.
var runTestHelper = func() {}

func TestMain(m *testing.M) {
	runTestHelper()
	finish := hostenv.Isolate()
	// Commands resolve the skills ref through the CLI compatibility manifest.
	// Use the embedded copy so tests that don't pin a ref skip the GitHub fetch
	// and its retries; tests of the fetch set this back to false.
	os.Setenv("DATABRICKS_FORCE_EMBEDDED_COMPAT", "true")
	// The embedded manifest tracks the latest skills release, so the lookup
	// answers with the release the embedded manifest names instead of reading
	// the skills host. Tests of the lookup replace it.
	skills.LatestSkillsReleaseRefFn = embeddedSkillsRelease
	os.Exit(finish(m.Run()))
}

// embeddedSkillsRelease answers the latest-release lookup with the release the
// embedded compatibility manifest names.
func embeddedSkillsRelease(context.Context) (string, error) {
	v, err := clicompat.ResolveEmbeddedAgentSkillsVersion()
	if err != nil {
		return "", err
	}
	return "v" + v, nil
}

// useRealSkillsReleaseLookup restores the latest-release lookup that TestMain
// replaces, for a test of the lookup against its own server.
func useRealSkillsReleaseLookup(t *testing.T) {
	t.Helper()
	prev := skills.LatestSkillsReleaseRefFn
	t.Cleanup(func() { skills.LatestSkillsReleaseRefFn = prev })
	skills.LatestSkillsReleaseRefFn = skills.FetchLatestSkillsReleaseRef
}
