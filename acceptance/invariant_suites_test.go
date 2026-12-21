package acceptance_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/testutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (vr *variantRun) verifyNoDrift() {
	vr.t.Helper()
	planJSON := vr.mustCLI("bundle", "plan", "-o", "json")
	verifyNoDriftJSON(vr.t, planJSON)
}

func (vr *variantRun) verifyUpdate() {
	vr.t.Helper()
	planJSON := vr.mustCLI("bundle", "plan", "-o", "json")
	verifyUpdateJSON(vr.t, planJSON)
}

func (vr *variantRun) writePlanFile(filename string) string {
	vr.t.Helper()
	planJSON := vr.mustCLI("bundle", "plan", "-o", "json")
	p := filepath.Join(vr.tmpDir, filename)
	require.NoError(vr.t, os.WriteFile(p, []byte(planJSON), 0o600))
	return p
}

func (vr *variantRun) runNoDrift() {
	defer vr.setupWithCleanup()()

	deployArgs := []string{"bundle", "deploy"}
	if vr.readPlan {
		planPath := vr.writePlanFile("plan.json")
		deployArgs = append(deployArgs, "--plan", planPath)
	}
	vr.mustCLI(deployArgs...)
	vr.verifyNoDrift()

	configPath := filepath.Join(vr.tmpDir, "databricks.yml")
	rawConfig, err := os.ReadFile(configPath)
	require.NoError(vr.t, err)
	if !vr.readPlan && strings.Contains(string(rawConfig), "# CAN_REMOVE") {
		stripped := stripCanRemoveLines(string(rawConfig))
		require.NoError(vr.t, os.WriteFile(configPath, []byte(stripped), 0o600))
		vr.verifyUpdate()
		vr.mustCLI("bundle", "deploy")
		vr.verifyNoDrift()
	}
}

func (vr *variantRun) runMigrate(autoMigrate bool) {
	vr.unsetEnv("DATABRICKS_BUNDLE_ENGINE")
	defer vr.setupWithCleanup()()

	reqFixture := filepath.Join(invariantRootDir, "fixtures", vr.inputConfig+".requests.json")
	stateFixture := filepath.Join(invariantRootDir, "fixtures", vr.inputConfig+".tfstate")
	vr.replayTFState(reqFixture, stateFixture)

	if autoMigrate {
		vr.mustCLI("bundle", "deploy")
	} else {
		args := []string{"bundle", "deployment", "migrate"}
		if vr.inputConfig == "job_with_depends_on.yml.tmpl" {
			args = append(args, "--noplancheck")
		}
		vr.mustCLI(args...)
	}

	vr.verifyNoDrift()
}

func (vr *variantRun) runContinue293() {
	cli293, err := vr.runner.getCLI293()
	require.NoError(vr.t, err)

	defer vr.setupWithCleanup()()

	// Seed deploy with v0.293.0 CLI binary.
	envSlice := append(mapToEnvSlice(vr.variantEnv), "GOMAXPROCS=2")
	seedCmd := exec.CommandContext(vr.ctx, cli293, "bundle", "deploy")
	seedCmd.Dir = vr.tmpDir
	seedCmd.Env = envSlice
	seedOut, err := seedCmd.CombinedOutput()
	assertNoPanicOrInternalError(vr.t, string(seedOut), err)
	require.NoErrorf(vr.t, err, "cli 0.293.0 bundle deploy failed:\n%s", seedOut)

	// Deploy with current in-process CLI on top of v0.293.0 state.
	vr.mustCLI("bundle", "deploy")
	vr.verifyNoDrift()

	planText := vr.mustCLI("bundle", "plan")
	assert.Contains(vr.t, planText, "Plan: 0 to add, 0 to change, 0 to delete")
}

func (vr *variantRun) runDeleteIdempotent() {
	defer vr.setupWithCleanup()()

	bundleName := "test-bundle-" + vr.uniqueName
	statePath := "/Workspace/Users/" + vr.currentUser + "/.bundle/" + bundleName + "/default/state"

	deployArgs := []string{"bundle", "deploy"}
	if vr.readPlan {
		deployArgs = append(deployArgs, "--plan", vr.writePlanFile("plan_initial.json"))
	}
	vr.mustCLI(deployArgs...)

	dotDatabricks := filepath.Join(vr.tmpDir, ".databricks")
	backupDir := filepath.Join(vr.tmpDir, ".databricks.backup")
	testutil.CopyDirectory(vr.t, dotDatabricks, backupDir)

	emptyConfig := fmt.Sprintf("bundle:\n  name: %s\n\nresources: {}\n", bundleName)
	require.NoError(vr.t, os.WriteFile(filepath.Join(vr.tmpDir, "databricks.yml"), []byte(emptyConfig), 0o600))

	deleteArgs := []string{"bundle", "deploy", "--auto-approve"}
	if vr.readPlan {
		deleteArgs = append(deleteArgs, "--plan", vr.writePlanFile("plan_delete.json"))
	}
	vr.mustCLI(deleteArgs...)

	require.NoError(vr.t, os.RemoveAll(dotDatabricks))
	require.NoError(vr.t, os.Rename(backupDir, dotDatabricks))

	vr.mustCLI("workspace", "delete", "--recursive", statePath)

	delete2Args := []string{"bundle", "deploy", "--auto-approve"}
	if vr.readPlan {
		delete2Args = append(delete2Args, "--plan", vr.writePlanFile("plan_delete2.json"))
	}
	vr.mustCLI(delete2Args...)
}

func (vr *variantRun) runDestroyIdempotent() {
	defer vr.setupWithCleanup()()

	bundleName := "test-bundle-" + vr.uniqueName
	rootPath := "/Workspace/Users/" + vr.currentUser + "/.bundle/" + bundleName + "/default"

	deployArgs := []string{"bundle", "deploy"}
	if vr.readPlan {
		deployArgs = append(deployArgs, "--plan", vr.writePlanFile("plan_initial.json"))
	}
	vr.mustCLI(deployArgs...)

	dotDatabricks := filepath.Join(vr.tmpDir, ".databricks")
	backupDir := filepath.Join(vr.tmpDir, ".databricks.backup")
	testutil.CopyDirectory(vr.t, dotDatabricks, backupDir)

	vr.mustCLI("bundle", "destroy", "--auto-approve")

	require.NoError(vr.t, os.RemoveAll(dotDatabricks))
	require.NoError(vr.t, os.Rename(backupDir, dotDatabricks))

	vr.mustCLI("workspace", "mkdirs", rootPath)
	vr.mustCLI("bundle", "destroy", "--auto-approve")
}

func (vr *variantRun) runValidateBitmap() {
	vr.renderConfig()

	vr.mustCLI("bundle", "validate")
	vr.mustCLI("bundle", "validate", "-o", "json")

	bitmapText := vr.mustCLI("bundle", "bitmap", "bitmap", "-o", "text")
	assert.Contains(vr.t, bitmapText, "P   bundle.name")

	bitmapJSON := vr.mustCLI("bundle", "bitmap", "bitmap", "-o", "json")
	bitmapEncoded := vr.mustCLI("bundle", "bitmap", "bitmap")

	decodedText := vr.mustCLIWithStdin(bitmapEncoded, "bundle", "bitmap", "decode")
	decodedJSON := vr.mustCLIWithStdin(bitmapEncoded, "bundle", "bitmap", "decode", "-o", "json")

	assert.Equal(vr.t, bitmapText, decodedText)
	assert.Equal(vr.t, bitmapJSON, decodedJSON)

	worker, err := vr.runner.getBitmapWorker()
	require.NoError(vr.t, err)
	pyText, pyJSON, err := worker.decode(bitmapEncoded)
	require.NoError(vr.t, err)
	assert.Equal(vr.t, bitmapText, pyText)
	assert.Equal(vr.t, bitmapJSON, pyJSON)
}

func assertNoPanicOrInternalError(t *testing.T, output string, err error) {
	t.Helper()
	assert.NotContains(t, output, "panic:")
	assert.NotContains(t, output, "internal error")
	if err != nil {
		assert.NotContains(t, err.Error(), "panic:")
		assert.NotContains(t, err.Error(), "internal error")
	}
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
