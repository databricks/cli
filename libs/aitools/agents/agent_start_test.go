package agents

import (
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// skipUnlessStartTimeKnown skips a test that needs the start time of a process,
// which is read on Linux and macOS only.
func skipUnlessStartTimeKnown(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the start time of a process is read on Linux and macOS only")
	}
}

func TestLinuxStartTime(t *testing.T) {
	stat := "4242 (my (odd) cmd) S 1 4242 4242 0 -1 4194560 100 0 0 0 1 2 0 0 20 0 1 0 12345 1000 10"
	now := time.Unix(1700001000, 500_000_000)
	// Boot = now - uptime = 1700000000.25; start = boot + 123.45 s.
	got, err := linuxStartTime(stat, "1000.25 4000.10\n", "btime 1700000000\n", now)
	require.NoError(t, err)
	assert.Equal(t, time.Unix(1700000000, 250_000_000).Add(123450*time.Millisecond), got)

	// Without a usable uptime, btime is the fallback.
	got, err = linuxStartTime(stat, "", "cpu 1 2 3\nbtime 1700000000\nprocesses 5\n", now)
	require.NoError(t, err)
	assert.Equal(t, time.Unix(1700000000, 0).Add(123450*time.Millisecond), got)

	_, err = linuxStartTime("garbage", "1.0", "btime 1", now)
	assert.Error(t, err)
	_, err = linuxStartTime(stat, "x", "cpu 1", now)
	assert.Error(t, err)
}

func TestParseUptime(t *testing.T) {
	d, ok := parseUptime("350735.47 234388.90\n")
	require.True(t, ok)
	assert.Equal(t, 350735470*time.Millisecond, d.Round(time.Millisecond))
	for _, bad := range []string{"", "  ", "abc 1", "-1 2", "0"} {
		_, ok := parseUptime(bad)
		assert.False(t, ok, bad)
	}
}

func TestProcessStartTimeOfThisProcess(t *testing.T) {
	skipUnlessStartTimeKnown(t)
	start, err := processStartTime(os.Getpid())
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), start, time.Hour)
	assert.False(t, start.After(time.Now().Add(time.Second)))
}

// CLAUDE_PID names the agent's process: an empty or invalid value, or a pid that
// cannot be read, leaves the start time unknown.
func TestAgentStartTimeReadsClaudePID(t *testing.T) {
	skipUnlessStartTimeKnown(t)
	for _, tc := range []struct {
		name  string
		pid   string
		known bool
	}{
		{name: "unset", pid: "", known: false},
		{name: "not a pid", pid: "not-a-pid", known: false},
		{name: "this process", pid: strconv.Itoa(os.Getpid()), known: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), "CLAUDE_PID", tc.pid)
			_, ok := agentStartTime(ctx)
			assert.Equal(t, tc.known, ok)
		})
	}
}
