package aircmd

import (
	"bytes"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pinWrapUpHintClock(t *testing.T, now time.Time) {
	t.Helper()
	orig := wrapUpHintClock
	wrapUpHintClock = func() time.Time { return now }
	t.Cleanup(func() { wrapUpHintClock = orig })
}

func TestWrapUpHintText(t *testing.T) {
	assert.Equal(t, "Run `databricks air run --wrap-up-2026` to see your 2026 in a wrap", wrapUpHint)
}

func TestWrapUpHintActive(t *testing.T) {
	tests := []struct {
		now  time.Time
		want bool
	}{
		{time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC), false},
		{time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), true},
		{time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC), true},
		{time.Date(2027, 1, 31, 23, 59, 59, 0, time.UTC), true},
		{time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC), false},
		{time.Date(2025, 12, 15, 0, 0, 0, 0, time.UTC), false},
		{time.Date(2027, 12, 15, 0, 0, 0, 0, time.UTC), false},
	}
	for _, tc := range tests {
		t.Run(tc.now.Format(time.RFC3339), func(t *testing.T) {
			assert.Equal(t, tc.want, wrapUpHintActive(tc.now))
		})
	}
}

func TestWrapUpHintUsesLocalDate(t *testing.T) {
	// 2026-12-01T02:00Z is still November 30 in Los Angeles.
	la := time.FixedZone("PST", -8*3600)
	assert.False(t, wrapUpHintActive(time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC).In(la)))
}

// runSubmitSplitStreams runs a non-watch `air run` and returns stdout and stderr
// separately, so tests can tell which stream the hint went to.
func runSubmitSplitStreams(t *testing.T, out flags.Output) (stdout, stderr string) {
	t.Helper()
	srv, _ := submitServer(t)
	cmd := withOutput(newRunCommand(true), out)
	require.NoError(t, cmd.Flags().Set("file", writeConfigFile(t, "run.yaml", minimalConfig)))

	var outBuf, errBuf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), out, nil, &outBuf, &errBuf, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
	cmd.SetContext(ctx)
	cmd.SetOut(&outBuf)
	require.NoError(t, cmd.RunE(cmd, nil))
	return outBuf.String(), errBuf.String()
}

func TestRunPrintsWrapUpHint(t *testing.T) {
	inWindow := time.Date(2026, 12, 15, 9, 0, 0, 0, time.Local)
	afterWindow := time.Date(2027, 2, 1, 9, 0, 0, 0, time.Local)

	tests := []struct {
		name     string
		output   flags.Output
		now      time.Time
		wantHint bool
	}{
		{"text in window", flags.OutputText, inWindow, true},
		{"text after window", flags.OutputText, afterWindow, false},
		{"json in window", flags.OutputJSON, inWindow, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pinWrapUpHintClock(t, tc.now)
			stdout, stderr := runSubmitSplitStreams(t, tc.output)

			assert.NotContains(t, stdout, wrapUpHint, "the hint must never reach stdout")
			if tc.wantHint {
				assert.Contains(t, stderr, wrapUpHint)
			} else {
				assert.NotContains(t, stderr, wrapUpHint)
			}
		})
	}
}
