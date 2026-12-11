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

// agentPIDEnvs name env vars that hold the calling agent's process id. Claude
// Code sets CLAUDE_PID in the shells it spawns; no other agent is known to.
var agentPIDEnvs = []string{"CLAUDE_PID"}

// agentEditMargin is how long after the agent's start a file must change to
// count as its edit. The start time is only as precise as the clock ticks,
// and a harness writes the task's files just before it starts the agent.
const agentEditMargin = 2 * time.Second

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
	for _, name := range agentPIDEnvs {
		pid, err := strconv.Atoi(env.Get(ctx, name))
		if err != nil || pid <= 0 {
			continue
		}
		start, err := processStartTime(pid)
		if err == nil {
			return start, true
		}
	}
	return time.Time{}, false
}

// processStartTime returns when process pid started: from /proc on Linux, from
// ps on macOS, and an error elsewhere.
func processStartTime(pid int) (time.Time, error) {
	switch runtime.GOOS {
	case "linux":
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return time.Time{}, err
		}
		// Both are best-effort: linuxStartTime falls back from one to the other.
		uptime, _ := os.ReadFile("/proc/uptime")
		procStat, _ := os.ReadFile("/proc/stat")
		return linuxStartTime(string(stat), string(uptime), string(procStat), time.Now())
	case "darwin":
		out, err := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return time.Time{}, err
		}
		return time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.Join(strings.Fields(string(out)), " "), time.Local)
	}
	return time.Time{}, errStartTimeUnknown
}

// linuxStartTime returns the start time from a /proc/<pid>/stat line: the
// boot time plus the process's starttime field, in clock ticks since boot.
// The boot time is now minus /proc/uptime, which is sub-second; btime in
// /proc/stat is whole seconds, up to a second early, so it is only the
// fallback.
func linuxStartTime(stat, uptime, procStat string, now time.Time) (time.Time, error) {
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
	sinceBoot := time.Duration(ticks) * time.Second / linuxClockTicks
	if up, ok := parseUptime(uptime); ok {
		return now.Add(-up).Add(sinceBoot), nil
	}
	for line := range strings.SplitSeq(procStat, "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, err
			}
			return time.Unix(boot, 0).Add(sinceBoot), nil
		}
	}
	return time.Time{}, errors.New("no btime in /proc/stat")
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
