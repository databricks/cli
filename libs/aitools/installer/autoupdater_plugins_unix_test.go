//go:build unix

package installer

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// interruptedRunEnv makes TestRunInterruptedWhileAnAgentCLIRunsHelper run, in
// a helper process that TestRunReturnsWhenInterruptedWhileAnAgentCLIRuns
// interrupts: an agent CLI runner that ended the CLI by the signal would end
// the test binary. The value is the file that the agent CLI creates once it
// runs.
const interruptedRunEnv = "INSTALLER_TEST_INTERRUPTED_RUN_READY"

func TestRunInterruptedWhileAnAgentCLIRunsHelper(t *testing.T) {
	ready := os.Getenv(interruptedRunEnv)
	if ready == "" {
		t.Skip("run by TestRunReturnsWhenInterruptedWhileAnAgentCLIRuns")
	}
	sleep, err := exec.LookPath("sleep")
	require.NoError(t, err)
	ctx, _, dir := pluginUpdateHome(t)
	// Codex CLI's marketplace refresh never ends, and Copilot's CLI is not on
	// PATH.
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\n: > '"+ready+"'\nexec "+sleep+" 60\n"), 0o755))
	t.Setenv("PATH", bin)
	deps := pluginUpdateDeps(t, dir, "0.2.0", nil)
	// The real update, which runs the agent CLI.
	deps.UpdatePlugin = nil

	// main.go stops the run on Ctrl+C the same way.
	sigCtx, stop := process.NotifyInterrupt(ctx, process.InterruptSignals()...)
	err = AutoUpdater{
		GateOn:             func(context.Context, string) (bool, error) { return true, nil },
		AgentCLIsStoppable: func() bool { return true },
		InstallNoticeDelay: time.Hour,
		Deps:               deps,
	}.Run(sigCtx)
	assert.Equal(t, os.Interrupt, stop())
	assert.ErrorIs(t, err, errInterrupted)
}

// Ctrl+C while an agent CLI updates a plugin stops that agent CLI, and Run
// returns to its caller instead of ending the CLI: main.go sends the
// telemetry of the command that ran before the update, then ends the CLI by
// the signal.
func TestRunReturnsWhenInterruptedWhileAnAgentCLIRuns(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	helper := exec.Command(os.Args[0], "-test.run=^TestRunInterruptedWhileAnAgentCLIRunsHelper$", "-test.v")
	helper.Env = append(os.Environ(), interruptedRunEnv+"="+ready)
	var out bytes.Buffer
	helper.Stdout = &out
	helper.Stderr = &out
	require.NoError(t, helper.Start())
	t.Cleanup(func() { _ = helper.Process.Kill() })
	require.Eventually(t, func() bool {
		_, err := os.Stat(ready)
		return err == nil
	}, 10*time.Second, 10*time.Millisecond, "the agent CLI did not start")

	require.NoError(t, helper.Process.Signal(os.Interrupt))
	err := helper.Wait()
	require.NoError(t, err, "the helper did not return from Run; its output:\n%s", out.String())
	assert.Contains(t, out.String(), "--- PASS: TestRunInterruptedWhileAnAgentCLIRunsHelper")
}

// A plugin update whose agent CLI hangs ends at the time limit of the update:
// the agent CLI is stopped, the attempt fails as a plugin CLI timeout, and the
// skill update made before it is kept and reported.
func TestRunStopsAPluginUpdateThatHangsAtTheTimeLimit(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	require.NoError(t, err)
	ctx, stderr, dir := pluginUpdateHome(t)
	// Codex CLI's marketplace refresh never ends, and Copilot's CLI is not on
	// PATH.
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexec "+sleep+" 60\n"), 0o755))
	t.Setenv("PATH", bin)
	deps := pluginUpdateDeps(t, dir, "0.2.0", nil)
	// The real update, which runs the agent CLI.
	deps.UpdatePlugin = nil
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	start := time.Now()
	err = AutoUpdater{
		Now:                func() time.Time { return at },
		GateOn:             func(context.Context, string) (bool, error) { return true, nil },
		AgentCLIsStoppable: func() bool { return true },
		InstallTimeout:     time.Second,
		InstallNoticeDelay: time.Hour,
		Deps:               deps,
	}.Run(ctx)
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.Less(t, elapsed, 5*time.Second, "the run ended at the time limit, not with the agent CLI")
	assert.Equal(t, "Updated Databricks AI tools for Cursor. "+autoInstallNoticeCommands+"\n", stderr.String())
	assert.Equal(t, map[string]string{"databricks-sql": "0.2.0", agents.NameCodex: "0.2.6", agents.NameCopilot: "0.2.6"}, recordedVersions(t, dir))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: at, Consented: true, ID: "treatment-machine"}, s)
	assert.Equal(t, []protos.AitoolsAutoInstallEvent{
		{Outcome: protos.AitoolsAutoInstallOutcomeFailed, HoldoutArm: protos.AitoolsHoldoutArmTreatment, ErrorCategory: protos.AitoolsErrorCategoryPluginCLITimeout, FromRelease: "0.1.0"},
	}, autoInstallEvents(ctx))
}
