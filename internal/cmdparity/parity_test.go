// Package cmdparity runs every generated command that .codegen/sdk-go-coverage.txt marks
// modular once with the legacy Go SDK and once with the modular one, against a recording
// server, and checks that the requests, the output and the exit code are byte-equal, apart
// from the differences that the known-differences file lists.
package cmdparity

import (
	"os"
	"slices"
	"testing"

	"github.com/databricks/cli/internal/testutil/hostenv"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/stretchr/testify/require"
)

const (
	cliJSONPath          = "../../.codegen/cli.json"
	climodJSONPath       = "../../.codegen/climod/.codegen/cli.json"
	coveragePath         = "../../.codegen/sdk-go-coverage.txt"
	knownDifferencesPath = "../sdkgoparity/known_differences.json"
	cmdRoot              = "../../cmd"
)

// ciProviderEnv lists the variables through which the classic SDK finds the CI provider that it
// names in the User-Agent (useragent/cicd.go in databricks-sdk-go).
var ciProviderEnv = []string{
	"BITBUCKET_BUILD_NUMBER",
	"CIRCLECI",
	"CODEBUILD_BUILD_ARN",
	"GITHUB_ACTIONS",
	"GITLAB_CI",
	"JENKINS_URL",
	"PROJECT_ID",
	"TF_BUILD",
	"TFC_RUN_ID",
	"TRAVIS",
}

func TestMain(m *testing.M) {
	finish := hostenv.Isolate()
	// The expected diffs of known differences hold User-Agents, which must be the same on a
	// developer's machine and in CI.
	for _, key := range ciProviderEnv {
		os.Unsetenv(key)
	}
	useragent.ClearCache()
	os.Exit(finish(m.Run()))
}

func TestCommandParity(t *testing.T) {
	modular, err := readCoverage(coveragePath)
	require.NoError(t, err)
	known, err := loadKnown(knownDifferencesPath)
	require.NoError(t, err)
	branches, err := modularBranchGroups(cmdRoot)
	require.NoError(t, err)
	s := newSuite(t)

	// Plan every case before running any, so that the stale-entry check below sees them all
	// even when -run selects some.
	type plan struct {
		path  string
		cases []parityCase
		err   error
	}
	var plans []plan
	planned := map[[2]string]bool{}
	var waiting int
	for _, path := range modular {
		if !branches[commandGroup(path)] {
			waiting++
			continue
		}
		p := plan{path: path}
		c, err := s.resolve(path)
		if err == nil {
			p.cases, err = s.cases(t.Context(), c)
		}
		p.err = err
		for _, pc := range p.cases {
			planned[[2]string{path, pc.name}] = true
		}
		plans = append(plans, p)
	}
	t.Logf("%d commands are modular in %s but have no modular branch, since cligen's allowlist doesn't hold their groups", waiting, coveragePath)

	for _, p := range plans {
		t.Run(p.path, func(t *testing.T) {
			require.NoError(t, p.err)
			for _, pc := range p.cases {
				t.Run(pc.name, func(t *testing.T) {
					legacy := s.run(t, pc, legacySDK)
					modular := s.run(t, pc, modularSDK)
					problems := slices.Concat(
						checkExercised(pc, legacySDK, legacy),
						checkExercised(pc, modularSDK, modular),
						checkKnown(known, p.path, pc.name, differences(legacy, modular)),
					)
					for _, problem := range problems {
						t.Error(problem)
					}
				})
			}
		})
	}

	for _, e := range known {
		if e.suiteEntry() && !planned[[2]string{e.Command, e.Case}] {
			t.Errorf("stale known difference: %s %s is not a case of a command with a modular branch", e.Command, e.Case)
		}
	}
}
