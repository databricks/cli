package agents

import (
	"os"
	"runtime"
	"strconv"
	"strings"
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
	got, err := linuxStartTime(stat, "1000.25 4000.10\n", now)
	require.NoError(t, err)
	assert.Equal(t, time.Unix(1700000000, 250_000_000).Add(123450*time.Millisecond), got)

	// 10^10 ticks is 10^8 s since boot. Multiplying by a whole second before the
	// tick length would overflow a Duration.
	long := strings.Replace(stat, " 12345 ", " 10000000000 ", 1)
	got, err = linuxStartTime(long, "400000000 1\n", now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(-400000000*time.Second).Add(100000000*time.Second), got)

	// A start after now means the uptime is not the host's, as in some containers.
	_, err = linuxStartTime(stat, "10\n", now)
	assert.Error(t, err)
	// Without /proc/uptime there is no boot time, and no fallback.
	_, err = linuxStartTime(stat, "", now)
	assert.Error(t, err)
	_, err = linuxStartTime("garbage", "1.0", now)
	assert.Error(t, err)
	_, err = linuxStartTime(stat, "x", now)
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
	start, err := processStartTime(t.Context(), os.Getpid())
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
		{
			name: "unset",
		},
		{
			name: "not a pid",
			pid:  "not-a-pid",
		},
		{
			name:  "this process",
			pid:   strconv.Itoa(os.Getpid()),
			known: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), "CLAUDE_PID", tc.pid)
			_, ok := agentStartTime(ctx)
			assert.Equal(t, tc.known, ok)
		})
	}
}
