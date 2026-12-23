// Package invariant is the registry of the invariant suites and holds the checks they share.
// Each suite is a package in the subdir of the same name whose init registers it; TestInvariant
// (acceptance/invariant_test.go) imports them all and runs a suite's variants by its dir name.
package invariant

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RootDir is the invariant suites' directory, relative to acceptance/.
const RootDir = "bundle/invariant"

// Variant is one variant of a suite: a bundle dir with its config, environment and workspace.
type Variant interface {
	T() *testing.T
	Context() context.Context
	TmpDir() string
	UniqueName() string
	CurrentUser() string
	InputConfig() string
	ReadPlan() bool

	// Environ returns the variant's environment as sorted KEY=VALUE pairs.
	Environ() []string
	UnsetEnv(key string)

	// MustCLI runs the CLI (in-process, or the -clipath binary) and returns its stdout,
	// failing the test on error.
	MustCLI(args ...string) string
	MustCLIWithStdin(stdin string, args ...string) string

	// RenderConfig writes the bundle (data files and databricks.yml) into TmpDir.
	RenderConfig()
	// SetupWithCleanup renders the config and returns the cleanup to defer.
	SetupWithCleanup() func()
	// ReplayTFState replays recorded Terraform requests and state into the workspace.
	ReplayTFState(requestsFile, tfstateFile string)

	// CLI293 returns the path to the downloaded CLI v0.293.0 binary.
	CLI293() (string, error)
	// DecodeBitmapWithPython decodes a bundle bitmap with the Python implementation.
	DecodeBitmapWithPython(encoded string) (text, js string, err error)
}

// Suite runs one variant.
type Suite func(v Variant)

var suites = map[string]Suite{}

// Register registers a suite under the name of its dir.
func Register(name string, run Suite) {
	suites[name] = run
}

// Lookup returns the suite registered under name, or nil.
func Lookup(name string) Suite {
	return suites[name]
}

func VerifyNoDrift(v Variant) {
	v.T().Helper()
	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	verifyNoDriftJSON(v.T(), planJSON)
}

func VerifyUpdate(v Variant) {
	v.T().Helper()
	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	verifyUpdateJSON(v.T(), planJSON)
}

func WritePlanFile(v Variant, filename string) string {
	v.T().Helper()
	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	p := filepath.Join(v.TmpDir(), filename)
	require.NoError(v.T(), os.WriteFile(p, []byte(planJSON), 0o600))
	return p
}

func AssertNoPanicOrInternalError(t *testing.T, output string, err error) {
	t.Helper()
	assert.NotContains(t, output, "panic:")
	assert.NotContains(t, output, "internal error")
	if err != nil {
		assert.NotContains(t, err.Error(), "panic:")
		assert.NotContains(t, err.Error(), "internal error")
	}
}

type planFile struct {
	Plan map[string]struct {
		Action    string `json:"action"`
		ChangesID bool   `json:"changes_id"`
	} `json:"plan"`
}

// decodePlan decodes raw and requires its plan, as the bash verifiers' data["plan"] does.
func decodePlan(t *testing.T, raw string) planFile {
	t.Helper()
	var p planFile
	require.NoErrorf(t, json.Unmarshal([]byte(raw), &p), "invalid plan JSON:\n%s", raw)
	require.NotNilf(t, p.Plan, "plan JSON has no plan:\n%s", raw)
	return p
}

func verifyNoDriftJSON(t *testing.T, raw string) {
	t.Helper()
	p := decodePlan(t, raw)
	var changes []string
	for key, entry := range p.Plan {
		if entry.Action != "skip" {
			changes = append(changes, fmt.Sprintf("Unexpected action=%q for %s", entry.Action, key))
		}
	}
	slices.Sort(changes)
	require.Emptyf(t, changes, "drift detected:\n%s\nplan:\n%s", strings.Join(changes, "\n"), raw)
}

func verifyUpdateJSON(t *testing.T, raw string) {
	t.Helper()
	p := decodePlan(t, raw)
	updates := 0
	var unexpected []string
	for key, entry := range p.Plan {
		switch {
		case entry.ChangesID:
			unexpected = append(unexpected, "Unexpected ID change for "+key)
		case entry.Action == "update":
			updates++
		case entry.Action == "skip":
		default:
			unexpected = append(unexpected, fmt.Sprintf("Unexpected action=%q for %s", entry.Action, key))
		}
	}
	if updates == 0 {
		unexpected = append(unexpected, "Expected at least one update action, found none")
	}
	slices.Sort(unexpected)
	require.Emptyf(t, unexpected, "update check failed:\n%s\nplan:\n%s", strings.Join(unexpected, "\n"), raw)
}
