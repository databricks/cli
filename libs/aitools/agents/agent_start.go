package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/env"
)

// claudePIDEnv names the env var that Claude Code sets for its child processes, holding
// the agent's process id. The experiment trajectories showed it. Where it is missing,
// the edit clock falls back to the first CLI call.
const claudePIDEnv = "CLAUDE_PID"

// agentEditMargin is how long after the agent's start a file must change to
// count as its edit. The start time is only as precise as the clock ticks,
// and a harness writes the task's files just before it starts the agent.
const agentEditMargin = 2 * time.Second

// psTimeout bounds the ps call that reads a macOS process's start time.
const psTimeout = 5 * time.Second

// linuxClockTicks is USER_HZ, the unit of the start time in /proc/<pid>/stat.
// It is 100 on every Linux architecture Go supports.
const linuxClockTicks = 100

// errStartTimeUnknown reports that the start time of a process is not read on
// this OS. The edit clock then counts from the session's first hinted command.
var errStartTimeUnknown = errors.New("process start time is not read on this OS")

// agentStartTime returns when the calling agent's process started, or false
// when no agent pid is set or its start time cannot be read. A variable so
// tests can fake it.
var agentStartTime = func(ctx context.Context) (time.Time, bool) {
	pid, err := strconv.Atoi(env.Get(ctx, claudePIDEnv))
	if err != nil || pid <= 0 {
		return time.Time{}, false
	}
	start, err := processStartTime(ctx, pid)
	if err != nil {
		return time.Time{}, false
	}
	return start, true
}

// processStartTime returns when process pid started: from /proc on Linux, from
// ps on macOS, and an error elsewhere.
func processStartTime(ctx context.Context, pid int) (time.Time, error) {
	switch runtime.GOOS {
	case "linux":
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return time.Time{}, err
		}
		uptime, err := os.ReadFile("/proc/uptime")
		if err != nil {
			return time.Time{}, err
		}
		return linuxStartTime(string(stat), string(uptime), time.Now())
	case "darwin":
		// A bounded ps call: a hung lookup must not hold up the CLI's exit. LC_ALL=C keeps
		// the date in the English layout that the parse below expects.
		psCtx, cancel := context.WithTimeout(ctx, psTimeout)
		defer cancel()
		cmd := exec.CommandContext(psCtx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		if err != nil {
			return time.Time{}, err
		}
		return time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.Join(strings.Fields(string(out)), " "), time.Local)
	}
	return time.Time{}, errStartTimeUnknown
}

// linuxStartTime returns the start time from a /proc/<pid>/stat line: the boot
// time plus the process's starttime field, in clock ticks since boot. The boot
// time is now minus /proc/uptime. It fails when the start lies after now, which
// happens where the uptime is not the host's, as in some containers.
func linuxStartTime(stat, uptime string, now time.Time) (time.Time, error) {
	// The command name in parentheses may hold spaces; fields count after it.
	_, rest, ok := strings.CutLast(stat, ")")
	if !ok {
		return time.Time{}, errors.New("malformed /proc/<pid>/stat")
	}
	fields := strings.Fields(rest)
	// starttime is field 22 of the line; fields here start at field 3.
	const startField = 22 - 3
	if len(fields) <= startField {
		return time.Time{}, errors.New("short /proc/<pid>/stat")
	}
	ticks, err := strconv.ParseInt(fields[startField], 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	// A tick is a fraction of a second. Multiplying by the whole tick length
	// keeps the product in range for uptimes of years.
	sinceBoot := time.Duration(ticks) * (time.Second / linuxClockTicks)
	up, ok := parseUptime(uptime)
	if !ok {
		return time.Time{}, errors.New("no /proc/uptime")
	}
	start := now.Add(-up).Add(sinceBoot)
	if start.After(now) {
		return time.Time{}, errors.New("process start is after now")
	}
	return start, nil
}

// parseUptime returns the first field of /proc/uptime, the seconds since
// boot with a fraction.
func parseUptime(uptime string) (time.Duration, bool) {
	fields := strings.Fields(uptime)
	if len(fields) == 0 {
		return 0, false
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || secs <= 0 {
		return 0, false
	}
	return time.Duration(secs * float64(time.Second)), true
}
