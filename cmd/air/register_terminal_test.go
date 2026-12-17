package aircmd

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/flags"
	"github.com/stretchr/testify/assert"
)

// On a terminal, the spinner of air models register counts the time in front of its
// state, as it always has. The snapshot is styled, so the glyph is matched as a styled
// span, whichever frame it is on.
func TestRegisterWaitSpinnerOnATerminal(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{statusInProgress, statusInProgress, statusInProgress, statusSucceeded}
	fake.statusDelay = 300 * time.Millisecond
	cfg := writeConfigFile(t, "register.yaml", commandRegisterConfig)
	prog := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		var stdout bytes.Buffer
		_ = runModelCmdIn(t, ctx, newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputText, &stdout, srv.URL, "file", cfg, "idempotency-key", "key-1")
		return struct{}{}, nil
	})
	prog.WaitForOrExit("Copying the weights")
	assert.Regexp(t, `\d\d:\d\d \{fg=10\}\S\{/\} Copying the weights into version 3 of main.models.qwen \(IN_PROGRESS\)…`, prog.SnapshotStyled())
	_, _ = prog.Result()
}
