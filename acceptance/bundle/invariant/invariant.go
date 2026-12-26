// Package invariant is the registry of the invariant suites and holds the checks they share.
// Each suite is a package in the subdir of the same name whose init registers it; TestInvariant
// (acceptance/invariant_test.go) imports them all and runs a suite's variants by its dir name.
package invariant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	bundleenv "github.com/databricks/cli/bundle/env"

	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/testserver"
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
	// ReadPlan reports whether the variant deploys from a saved plan (READPLAN=1). A suite run
	// with READPLAN=1 that never asks fails (RunSuite), so the matrix can't list READPLAN for a
	// suite that ignores it.
	ReadPlan() bool
	// FixturePath returns the path of the config's fixture with suffix, e.g. ".tfstate":
	// fixtures/<config><suffix> under RootDir.
	FixturePath(suffix string) string

	// Environ returns the variant's environment as sorted KEY=VALUE pairs, and SetEnv sets one
	// for the commands that follow.
	Environ() []string
	SetEnv(key, value string)

	// MustCLI runs the CLI (in-process, or the -clipath binary) and returns its stdout,
	// failing the test on error.
	MustCLI(args ...string) string
	MustCLIWithStdin(stdin string, args ...string) string
	// RunCLI runs the CLI as MustCLI does and returns its result instead of failing the test.
	RunCLI(args ...string) (stdout, stderr string, err error)
	// CLICommand returns the command that runs the -clipath binary as RunCLI does, not started, or
	// nil for the in-process CLI.
	CLICommand(args ...string) *exec.Cmd
	// RunSQLStatements runs SQL statements on the default warehouse, each waiting up to
	// waitTimeout (as the Statement Execution API takes it, e.g. "45s").
	RunSQLStatements(statements []string, waitTimeout string)
	// SharedVenv returns a venv with databricks-bundles that all variants share, and CreateVenv
	// creates one at dir.
	SharedVenv() (string, error)
	CreateVenv(dir string) error

	// ExecCLI runs another CLI binary, such as CLI293, in TmpDir with Environ and env, and
	// returns its combined output.
	ExecCLI(binary string, env []string, args ...string) (string, error)

	// RenderConfig writes the bundle (data files and databricks.yml) into TmpDir, running the
	// config's Init hook first, and Cleanup destroys the bundle if deployed and runs its Cleanup
	// hook. RunSuite calls them
	// around every suite; suites don't.
	RenderConfig()
	Cleanup(deployed bool)
	// ReplayTFState replays recorded Terraform requests and state into the workspace.
	ReplayTFState(requestsFile, tfstateFile string)

	// WithT returns a copy of the variant for the subtest t. It uses the same bundle dir and
	// workspace, and its failures fail t.
	WithT(t *testing.T) Variant
	// WithoutDeadline returns a copy of the variant whose commands the variant's timeout doesn't
	// cut short, for a cleanup that bounds its own wait, such as a cloud sweep.
	WithoutDeadline() Variant
	// ExcludedBy returns the name of the EnvMatrixExclude rule that excludes the subtest named by
	// the extra pair SUBTEST=<name> in this variant, or "" if none does. A suite skips the subtests
	// excluded this way. A full TestInvariant run fails for a SUBTEST rule that excluded nothing.
	ExcludedBy(pairs ...string) string
	// Cloud reports whether the variant runs against a real workspace.
	Cloud() bool
	// RequestFaults returns the request faults of the variant's workspace on the fake server, or
	// of the proxy in front of the workspace for a suite that runs on cloud through one (see
	// INVARIANT_CLOUD_SUITES in acceptance/invariant_test.go), or nil.
	RequestFaults() *testserver.RequestFaults
	// WorkspaceSnapshot returns the fake server's state of the variant's workspace as JSON (see
	// testserver.Server.WorkspaceSnapshot), or nil on cloud.
	WorkspaceSnapshot() []byte
	// UseNewWorkspace points the commands that follow at a new, empty workspace of the fake
	// server. On cloud the workspace is shared, so it gives the variant a new unique name instead.
	UseNewWorkspace()
	// InProcess reports whether the CLI runs in the test process, with its WAL in memory: no
	// -clipath or -useversion.
	InProcess() bool
	// RecordNewWorkspace points the commands that follow at a new deterministic, recorded
	// workspace on a new in-memory fake server (testserver.Server.Replay of nothing).
	RecordNewWorkspace() *testserver.FakeWorkspace
	// UseReplayedWorkspace points the commands that follow at a new in-memory fake server with the
	// first k requests of rec replayed (testserver.Server.Replay).
	UseReplayedWorkspace(rec testserver.Recording, k int)
	// SetWALStore makes the commands that follow keep their WAL in store.
	SetWALStore(store dstate.WALStore)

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

// Names returns the names of the registered suites, sorted.
func Names() []string {
	return slices.Sorted(maps.Keys(suites))
}

// ConfigHooks are what a config needs done around every suite it runs in. Init runs before
// databricks.yml is rendered, so the environment it sets reaches the template; Cleanup runs after
// the bundle is destroyed. Either may be nil.
type ConfigHooks struct {
	Init    func(v Variant)
	Cleanup func(v Variant)
}

var configHooks = map[string]ConfigHooks{}

// RegisterConfigHooks registers the hooks of the config template named config, such as
// "feature.yml.tmpl". The package configs registers them, one file per config.
func RegisterConfigHooks(config string, hooks ConfigHooks) {
	configHooks[config] = hooks
}

// LookupConfigHooks returns the hooks registered for config, none if it has none.
func LookupConfigHooks(config string) ConfigHooks {
	return configHooks[config]
}

// ConfigHookNames returns the configs with registered hooks, sorted.
func ConfigHookNames() []string {
	return slices.Sorted(maps.Keys(configHooks))
}

// Lookup returns the suite registered under name, or nil.
func Lookup(name string) Suite {
	return suites[name]
}

// RunSuite runs one variant of a suite: it renders the bundle, runs the suite and then cleans
// up, also when the suite fails. The cleanup destroys the bundle only if the suite deployed
// something, which every suite but validate_bitmap does. A command that deploys counts before it
// runs, so a deploy that fails partway is destroyed too. It returns an error if the variant has
// READPLAN=1 and the suite never called ReadPlan.
func RunSuite(v Variant, run Suite) error {
	v.RenderConfig()
	tracked := &trackedVariant{Variant: v, tracking: &tracking{}}
	defer func() { v.Cleanup(tracked.deployed) }()
	run(tracked)
	if v.ReadPlan() && !tracked.readPlan {
		return errors.New("the variant has READPLAN=1 but the suite never called ReadPlan: drop READPLAN from its matrix or deploy from the plan")
	}
	return nil
}

// trackedVariant records what the suite did that RunSuite checks or cleans up after.
type trackedVariant struct {
	Variant
	*tracking
}

// tracking is shared by a trackedVariant and the copies WithT makes, so that a deploy or a
// ReadPlan in a subtest counts for the variant.
type tracking struct {
	readPlan bool
	deployed bool
}

func (v *trackedVariant) WithT(t *testing.T) Variant {
	return &trackedVariant{Variant: v.Variant.WithT(t), tracking: v.tracking}
}

func (v *trackedVariant) WithoutDeadline() Variant {
	return &trackedVariant{Variant: v.Variant.WithoutDeadline(), tracking: v.tracking}
}

func (v *trackedVariant) ReadPlan() bool {
	v.readPlan = true
	return v.Variant.ReadPlan()
}

func (v *trackedVariant) MustCLI(args ...string) string {
	v.deployed = v.deployed || isDeploy(args)
	return v.Variant.MustCLI(args...)
}

func (v *trackedVariant) MustCLIWithStdin(stdin string, args ...string) string {
	v.deployed = v.deployed || isDeploy(args)
	return v.Variant.MustCLIWithStdin(stdin, args...)
}

func (v *trackedVariant) RunCLI(args ...string) (string, string, error) {
	v.deployed = v.deployed || isDeploy(args)
	return v.Variant.RunCLI(args...)
}

func (v *trackedVariant) ExecCLI(binary string, env []string, args ...string) (string, error) {
	v.deployed = v.deployed || isDeploy(args)
	return v.Variant.ExecCLI(binary, env, args...)
}

// ReplayTFState creates the resources of the recorded deployment on the server.
func (v *trackedVariant) ReplayTFState(requestsFile, tfstateFile string) {
	v.deployed = true
	v.Variant.ReplayTFState(requestsFile, tfstateFile)
}

// isDeploy reports whether CLI args are a command that creates resources.
func isDeploy(args []string) bool {
	return len(args) >= 2 && args[0] == "bundle" && args[1] == "deploy"
}

// VerifyNoDrift checks that every action of the JSON plan is "skip", a strict superset of the
// text plan's "Plan: 0 to add, 0 to change, 0 to delete".
//
// A config that caps the deploy's wait (DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT) can leave a resource
// still settling, so the next plan only waits for it: a state-only update that changes nothing
// (see deployplan.PlanEntry.Settling). That is accepted too.
func VerifyNoDrift(v Variant) {
	v.T().Helper()
	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	verifyNoDriftJSON(v.T(), planJSON, "detected", capsWait(v))
}

// VerifyNoDriftAfterReplay is VerifyNoDrift after ReplayTFState, which always accepts a resource
// still settling. The replay sends Terraform's writes but not the reads Terraform waited with, so
// the fake still holds a resource it creates in a transitional state there.
func VerifyNoDriftAfterReplay(v Variant) {
	v.T().Helper()
	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	verifyNoDriftJSON(v.T(), planJSON, "detected", true)
}

// capsWait reports whether the variant caps the deploy's waits.
func capsWait(v Variant) bool {
	for _, kv := range v.Environ() {
		if strings.HasPrefix(kv, bundleenv.ResourceMaxWaitVariable+"=") {
			return true
		}
	}
	return false
}

// VerifyUpdate checks that the plan updates at least one resource in place and does nothing more
// drastic: no_drift uses it after dropping an optional field, whose removal must be seen as an
// update, never ignored (all "skip") and never a create, delete or recreate.
func VerifyUpdate(v Variant) {
	v.T().Helper()
	planJSON := v.MustCLI("bundle", "plan", "-o", "json")
	verifyUpdateJSON(v.T(), planJSON)
}

// VerifyChange checks that the plan updates or creates at least one resource and deletes, recreates
// or changes the ID of none: a config edit that plans only skips was ignored, and one that
// recreates is either in recreate_on_changes by mistake or needs a RECREATE_TO marker instead.
// where names the edit in the failure.
func VerifyChange(v Variant, where string) {
	v.T().Helper()
	raw := v.MustCLI("bundle", "plan", "-o", "json")
	p := decodePlan(v.T(), raw)
	changed := false
	var unexpected []string
	for key, entry := range p.Plan {
		switch {
		case entry.Action == "skip":
		case entry.Action == "delete" || entry.Action == "recreate" || entry.ChangesID:
			unexpected = append(unexpected, fmt.Sprintf("Unexpected action=%q changes_id=%v for %s", entry.Action, entry.ChangesID, key))
		default:
			changed = true
		}
	}
	if !changed {
		unexpected = append(unexpected, "Expected a change, the plan has only skips")
	}
	slices.Sort(unexpected)
	require.Emptyf(v.T(), unexpected, "plan %s:\n%s\nplan:\n%s", where, strings.Join(unexpected, "\n"), raw)
}

// VerifyRecreate checks that the plan recreates at least one resource and deletes none.
func VerifyRecreate(v Variant, where string) {
	v.T().Helper()
	raw := v.MustCLI("bundle", "plan", "-o", "json")
	p := decodePlan(v.T(), raw)
	recreated := false
	var unexpected []string
	for key, entry := range p.Plan {
		switch entry.Action {
		case "recreate":
			recreated = true
		case "delete":
			unexpected = append(unexpected, "Unexpected delete of "+key)
		}
	}
	if !recreated {
		unexpected = append(unexpected, "Expected a recreate, the plan has none")
	}
	slices.Sort(unexpected)
	require.Emptyf(v.T(), unexpected, "plan %s:\n%s\nplan:\n%s", where, strings.Join(unexpected, "\n"), raw)
}

// ApplyRecreateMarkers applies the config's enabled RECREATE_TO markers to databricks.yml and
// returns how many it applied.
func ApplyRecreateMarkers(v Variant) int {
	t := v.T()
	raw := readConfig(v)
	markers, err := ParseMarkers(raw)
	require.NoError(t, err)
	recreate := RecreateMarkers(markers)
	if len(recreate) == 0 {
		return 0
	}
	config, err := ApplyMarkers(raw, recreate)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath(v), []byte(config), 0o600))
	return len(recreate)
}

// VerifyNoDriftAfter is VerifyNoDrift with where, the step before it, in the failure.
func VerifyNoDriftAfter(v Variant, where string) {
	v.T().Helper()
	verifyNoDriftJSON(v.T(), v.MustCLI("bundle", "plan", "-o", "json"), "after "+where, capsWait(v))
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
	Plan map[string]planFileEntry `json:"plan"`
}

type planFileEntry struct {
	Action    string `json:"action"`
	ChangesID bool   `json:"changes_id"`
	StateOnly bool   `json:"state_only"`
	Settling  bool   `json:"settling"`
	Changes   map[string]struct {
		Action string `json:"action"`
	} `json:"changes"`
}

// hasChange reports whether any change of the entry applies.
func (e planFileEntry) hasChange() bool {
	for _, ch := range e.Changes {
		if ch.Action != "skip" {
			return true
		}
	}
	return false
}

// decodePlan decodes raw and requires its plan, as the bash verifiers' data["plan"] does.
func decodePlan(t *testing.T, raw string) planFile {
	t.Helper()
	var p planFile
	require.NoErrorf(t, json.Unmarshal([]byte(raw), &p), "invalid plan JSON:\n%s", raw)
	require.NotNilf(t, p.Plan, "plan JSON has no plan:\n%s", raw)
	return p
}

// verifyNoDriftJSON fails unless the plan skips every resource. With allowSettling, a resource
// still settling, which the plan only waits for, also passes.
func verifyNoDriftJSON(t *testing.T, raw, where string, allowSettling bool) {
	t.Helper()
	p := decodePlan(t, raw)
	var changes []string
	for key, entry := range p.Plan {
		onlyWaits := entry.Action == "update" && entry.StateOnly && entry.Settling && !entry.hasChange()
		if entry.Action != "skip" && (!allowSettling || !onlyWaits) {
			changes = append(changes, fmt.Sprintf("Unexpected action=%q for %s", entry.Action, key))
		}
	}
	slices.Sort(changes)
	require.Emptyf(t, changes, "drift %s:\n%s\nplan:\n%s", where, strings.Join(changes, "\n"), raw)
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

// StripCanRemoveFields drops the lines tagged "# CAN_REMOVE" from databricks.yml (see no_drift).
func StripCanRemoveFields(v Variant) {
	configPath := filepath.Join(v.TmpDir(), "databricks.yml")
	rawConfig, err := os.ReadFile(configPath)
	require.NoError(v.T(), err)
	require.NoError(v.T(), os.WriteFile(configPath, []byte(stripCanRemoveLines(string(rawConfig))), 0o600))
}

func stripCanRemoveLines(s string) string {
	var out strings.Builder
	for line := range strings.SplitAfterSeq(s, "\n") {
		if strings.Contains(line, "# CAN_REMOVE") {
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}
