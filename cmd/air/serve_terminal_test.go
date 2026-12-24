package aircmd

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a terminal, the spinner's counter is the time this command has waited, in front of
// the state, as it always was, starting at 00:00 even for an update started long before; the server's message on this command's version follows the
// state, capped. The snapshot is styled, so the glyph is matched as a styled span, whichever
// frame it is on.
func TestServeWaitSpinnerOnATerminal(t *testing.T) {
	long := "Deploying " + strings.Repeat("x", 100)
	tests := []struct {
		name     string
		endpoint *servingEndpoint
		wait     string
		want     string
		// notice, when set, is the start of a note the wait prints on its first poll. It
		// must start a line: a note written past the spinner would follow its text.
		notice string
	}{
		{
			name:     "own update's message after the state, with the counter in front",
			endpoint: ownUpdateEndpoint("qwen-4", creatingState, time.Now().Add(-37*time.Minute).UnixMilli()),
			wait:     "Deploying served entities.",
			want:     `00:0[0-2] \{fg=10\}\S\{/\} Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\): Deploying served entities\.`,
			notice:   "Endpoint qwen-chat: version 4 of main.models.qwen hasn't become ready after 37 minutes.",
		},
		{
			name:     "a long message is cut to the wait line's width",
			endpoint: ownUpdateEndpoint("qwen-4", serving.ServedModelState{DeploymentStateMessage: long}, 0),
			wait:     "Deploying xxxx",
			want:     `\d\d:\d\d \{fg=10\}\S\{/\} Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\): Deploying x+…`,
		},
		{
			name:     "behind another update: the counter in front, the state alone",
			endpoint: otherUpdateEndpoint(time.Now().Add(-37 * time.Minute).UnixMilli()),
			wait:     "Waiting for endpoint qwen-chat (NOT_READY",
			want:     `\d\d:\d\d \{fg=10\}\S\{/\} Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\)…`,
			notice:   "Endpoint qwen-chat is being updated to serve",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoints := newFakeEndpoints(t, tt.endpoint)
			// The endpoint answers once the spinner has drawn a frame, so a notice from
			// the first poll always comes after it, as it does when a poll is slow.
			drawn := make(chan struct{})
			closeDrawn := sync.OnceFunc(func() { close(drawn) })
			endpoints.onRead = func(int) {
				select {
				case <-drawn:
				case <-time.After(10 * time.Second):
				}
			}
			srv, _ := serveServer(t, endpoints, commandMLmodel)
			cfg := writeConfigFile(t, "serve.yaml", minimalServeConfig)
			// The endpoint never finishes its update, so the wait ends on --timeout.
			prog := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
				var stdout bytes.Buffer
				_ = runModelCmdIn(t, ctx, newServeCommand(), flags.OutputText, &stdout, srv.URL, "file", cfg, "watch", "true", "timeout", "2s")
				return struct{}{}, nil
			})
			t.Cleanup(closeDrawn)
			// Any counter: the first frame seen may already be a second in.
			prog.WaitForOrExit("00:")
			closeDrawn()
			prog.WaitForOrExit(tt.wait)
			if tt.notice != "" {
				require.True(t, prog.WaitForOrExit(tt.notice), "notice never appeared; screen:\n%s", prog.Snapshot().Text())
				assert.Regexp(t, `(?m)^`+regexp.QuoteMeta(tt.notice), prog.Snapshot().Text())
			}
			snap := prog.SnapshotStyled()
			assert.Regexp(t, tt.want, snap)
			if strings.Contains(tt.name, "long") {
				assert.NotContains(t, snap, strings.Repeat("x", 60))
			}
			// The counter is this command's time waited: a wait on an update started 37 minutes
			// ago still starts at 00:00.
			assert.NotContains(t, snap, "37:")
			_, _ = prog.Result()
		})
	}
}
