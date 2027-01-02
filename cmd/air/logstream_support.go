package aircmd

import (
	"container/list"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
)

// seenRecord keys the dedup set. Older responses without record IDs fall back
// to timestamp and body, since distinct lines can share a timestamp.
type seenRecord struct {
	recordID string
	nano     int64
	body     string
}

type seenEntry struct {
	key  seenRecord
	nano int64
}

// seenSet is an insertion-ordered set bounded to a capacity, evicting the
// oldest-inserted entry first.
type seenSet struct {
	cap   int
	items map[seenRecord]*list.Element
	order *list.List
}

func newSeenSet(capacity int) *seenSet {
	return &seenSet{
		cap:   capacity,
		items: make(map[seenRecord]*list.Element),
		order: list.New(),
	}
}

func seenRecordKey(record logRecord) seenRecord {
	if record.RecordID != "" {
		return seenRecord{recordID: record.RecordID}
	}
	return seenRecord{nano: record.nano(), body: record.Body}
}

func (s *seenSet) has(record logRecord) bool {
	_, ok := s.items[seenRecordKey(record)]
	return ok
}

func (s *seenSet) add(record logRecord) int64 {
	key := seenRecordKey(record)
	if _, ok := s.items[key]; ok {
		return 0
	}
	s.items[key] = s.order.PushBack(seenEntry{key: key, nano: record.nano()})
	if s.order.Len() > s.cap {
		oldest := s.order.Front()
		s.order.Remove(oldest)
		evicted := oldest.Value.(seenEntry)
		delete(s.items, evicted.key)
		return evicted.nano
	}
	return 0
}

func (s *seenSet) removeBefore(nano int64) {
	for element := s.order.Front(); element != nil; {
		next := element.Next()
		entry := element.Value.(seenEntry)
		if entry.nano != 0 && entry.nano < nano {
			s.order.Remove(element)
			delete(s.items, entry.key)
		}
		element = next
	}
}

// The AIR entry script ends every attempt's output, successful or not, with an
// execution summary whose last three lines are:
//
//	Time in container: 1.2s
//	Completed at ...   (or: ERROR: Script failed with exit code N after Ns)
//	================================
const (
	summaryContainerTimePrefix = "Time in container: "
	summaryCompletedPrefix     = "Completed at "
	summaryFailedPrefix        = "ERROR: Script failed with exit code "
	summaryClosingRule         = "================================"
)

// summaryTracker reports whether the most recently emitted lines are the end
// of the entry script's execution summary. It only decides how long to keep
// polling for late log records; the run's outcome always comes from the Jobs
// run state, because user code can print the same lines.
type summaryTracker struct {
	// previous holds the last two emitted lines, newest last.
	previous [2]string
	ended    bool
}

func (s *summaryTracker) observe(body string) {
	s.ended = body == summaryClosingRule &&
		strings.HasPrefix(s.previous[0], summaryContainerTimePrefix) &&
		(strings.HasPrefix(s.previous[1], summaryCompletedPrefix) || strings.HasPrefix(s.previous[1], summaryFailedPrefix))
	s.previous[0], s.previous[1] = s.previous[1], body
}

// logEvent is one JSONL streaming event.
type logEvent struct {
	Type string `json:"type"`
	TS   string `json:"ts"`
	Node int    `json:"node"`
	Line string `json:"line"`
}

// printLogEvent writes a single JSONL event line for --json streaming output.
func printLogEvent(out io.Writer, eventType string, node int, line string) {
	b, err := json.Marshal(logEvent{
		Type: eventType,
		TS:   time.Now().UTC().Format(time.RFC3339),
		Node: node,
		Line: line,
	})
	if err != nil {
		return
	}
	fmt.Fprintln(out, string(b))
}

type retryEvent struct {
	Type       string `json:"type"`
	TS         string `json:"ts"`
	Retry      int    `json:"retry"`
	MaxRetries *int   `json:"max_retries,omitempty"`
}

func printRetryEvent(out io.Writer, retry int, maxRetries *int) {
	b, err := json.Marshal(retryEvent{
		Type:       "RETRY",
		TS:         time.Now().UTC().Format(time.RFC3339),
		Retry:      retry,
		MaxRetries: maxRetries,
	})
	if err != nil {
		return
	}
	fmt.Fprintln(out, string(b))
}

// submittedEvent is the JSONL event `air run --watch -o json` emits before the
// streamed log events, so a consumer sees the run id immediately.
type submittedEvent struct {
	Type         string `json:"type"`
	TS           string `json:"ts"`
	RunID        string `json:"run_id"`
	DashboardURL string `json:"dashboard_url"`
}

// printSubmittedEvent writes the SUBMITTED JSONL event.
func printSubmittedEvent(out io.Writer, runID, dashboardURL string) {
	b, err := json.Marshal(submittedEvent{
		Type:         "SUBMITTED",
		TS:           time.Now().UTC().Format(time.RFC3339),
		RunID:        runID,
		DashboardURL: dashboardURL,
	})
	if err != nil {
		return
	}
	fmt.Fprintln(out, string(b))
}

// statusEvent is a JSONL event emitted on each lifecycle transition while
// following a run with --watch.
type statusEvent struct {
	Type     string `json:"type"`
	TS       string `json:"ts"`
	Status   string `json:"status"`
	Previous string `json:"previous_status,omitempty"`
}

// printStatusEvent writes a STATUS JSONL event for a lifecycle transition.
func printStatusEvent(out io.Writer, current, previous string) {
	b, err := json.Marshal(statusEvent{
		Type:     "STATUS",
		TS:       time.Now().UTC().Format(time.RFC3339),
		Status:   current,
		Previous: previous,
	})
	if err != nil {
		return
	}
	fmt.Fprintln(out, string(b))
}

// newStatusTransitionReporter wraps a STATUS sink so a consumer sees each
// lifecycle transition once and never sees the run leave a terminal state.
// The Bricklens stream and its MLflow fallback track transitions separately, so
// without this guard a handoff re-reports states the consumer already saw.
// previous is always the last state actually reported.
func newStatusTransitionReporter(report func(current, previous string)) func(current, previous string) {
	lastReported := ""
	return func(current, _ string) {
		if current == lastReported || isTerminalDisplayState(lastReported) {
			return
		}
		report(current, lastReported)
		lastReported = current
	}
}

// isTerminalDisplayState reports whether a logRunStatus.displayState value is
// one a run never leaves.
func isTerminalDisplayState(state string) bool {
	return terminalResultStates[state] || terminalLifeCycleStates[state]
}

// waitingEvent is a JSONL event emitted while a run has produced no logs yet,
// each time the reason it is waiting changes, so a -o json consumer can tell a
// provisioning run from a hung command.
type waitingEvent struct {
	Type    string `json:"type"`
	TS      string `json:"ts"`
	Message string `json:"message"`
}

// printWaitingEvent writes a WAITING JSONL event.
func printWaitingEvent(out io.Writer, message string) {
	b, err := json.Marshal(waitingEvent{
		Type:    "WAITING",
		TS:      time.Now().UTC().Format(time.RFC3339),
		Message: message,
	})
	if err != nil {
		return
	}
	fmt.Fprintln(out, string(b))
}

// terminalEvent is the closing envelope `air run --watch -o json` emits after
// streaming, carrying the run's terminal status.
type terminalEvent struct {
	V    int       `json:"v"`
	TS   string    `json:"ts"`
	Data runResult `json:"data"`
}

// printTerminalEvent writes the closing terminal-status envelope, matching the
// shape of renderEnvelope(runResult).
func printTerminalEvent(out io.Writer, runID, status, dashboardURL string) {
	b, err := json.Marshal(terminalEvent{
		V:  envelopeVersion,
		TS: time.Now().UTC().Format(time.RFC3339),
		Data: runResult{
			Status:       status,
			RunID:        runID,
			DashboardURL: dashboardURL,
		},
	})
	if err != nil {
		return
	}
	fmt.Fprintln(out, string(b))
}

func printLogInterruption(out io.Writer, req logRequest) error {
	runID := strconv.FormatInt(req.runID, 10)
	resume := followLogsCommand(req)
	// The interruption is one record in the JSONL log stream.
	if err := json.NewEncoder(out).Encode(errorEnvelope{
		V:  envelopeVersion,
		TS: time.Now().UTC().Format(time.RFC3339),
		Error: jsonError{
			Code:    codeInterrupted,
			Kind:    "PERMANENT",
			Message: fmt.Sprintf("Stopped streaming logs for run %s locally. To reconnect, use\n  %s", runID, resume),
			Details: errorDetails{RunID: runID, ResumeCommand: resume},
		},
	}); err != nil {
		return err
	}
	return root.ErrAlreadyPrinted
}

const (
	missingRequirementsNoticePrefix = "No co-located requirements.yaml at "
	missingRequirementsNoticeSuffix = "; skipping requirements.yaml install."
)

// suppressLogLine reports whether a backend log line should be omitted.
func suppressLogLine(body string) bool {
	// This backend-derived notice is non-actionable noise because requirements.yaml
	// is not supported by Databricks Air and is rejected earlier.
	return strings.HasPrefix(body, missingRequirementsNoticePrefix) &&
		strings.HasSuffix(body, missingRequirementsNoticeSuffix)
}

// emitLogLine writes one relevant log line.
func emitLogLine(out io.Writer, req logRequest, body string) {
	if suppressLogLine(body) {
		return
	}
	if !req.jsonOutput {
		fmt.Fprintln(out, body)
		return
	}
	if matchFatalPattern(body) {
		printLogEvent(out, "ALERT", req.node, body)
	}
	printLogEvent(out, "LOG", req.node, body)
}

// emitNoLogs reports that a run or requested node produced no logs. A terminal
// run gets its termination reason; a still-active run is reported as having no
// logs yet, since the MLflow fallback is a one-shot that does not follow it to
// completion. Under --json it is a JSONL ERROR, so a consumer never sees an empty
// stream.
func emitNoLogs(out io.Writer, req logRequest, status logRunStatus) {
	subject := fmt.Sprintf("run %d", req.runID)
	if req.nodeSet {
		subject = fmt.Sprintf("node %d in run %d", req.node, req.runID)
	}

	// A past retry is finished even while a later retry runs, so report how it
	// ended rather than the run's current state.
	if req.attempt >= 0 && req.attempt < status.latestAttempt {
		if outcome, ok := status.attemptOutcomes[req.attempt]; ok {
			msg := fmt.Sprintf("No logs available for %s, retry %d. That retry ended in state %s", subject, req.attempt, outcome.resultState)
			if outcome.resultState == string(resultStatePreempted) {
				msg = fmt.Sprintf("No logs available for %s, attempt %d. That attempt was preempted and requeued as a new attempt", subject, req.attempt)
			}
			if outcome.message != "" {
				msg = fmt.Sprintf("%s: %s", msg, outcome.message)
			}
			emitLogMessage(out, req, msg)
			return
		}
	}

	var msg string
	if status.terminal() {
		msg = fmt.Sprintf("No logs available for %s. Run terminated in state %s", subject, status.displayState())
	} else {
		// The parent run reports RUNNING while its task still waits for compute;
		// call that PENDING, as air get does.
		state := status.displayState()
		if status.appearsPending() {
			state = "PENDING"
		}
		msg = fmt.Sprintf("No logs available yet for %s, which is still in state %s", subject, state)
	}
	if status.stateMessage != "" {
		msg = fmt.Sprintf("%s: %s", msg, status.stateMessage)
	}
	// Without --follow, air logs prints what exists and exits, so say how to wait.
	// Give the whole command: --download-to rejects --follow, so "pass --follow"
	// would not work there.
	if req.printOnce && !status.terminal() {
		msg = fmt.Sprintf("%s. Run %q to stream logs until the run completes", strings.TrimRight(msg, "."), followLogsCommand(req))
	}
	// Only the latest attempt was checked; earlier ones may have logs.
	if req.attempt < 0 && status.terminal() && status.latestAttempt > 0 {
		retry := "0"
		if status.latestAttempt > 1 {
			retry = fmt.Sprintf("N (0 through %d)", status.latestAttempt-1)
		}
		label := "Earlier retries"
		if status.preemptions > 0 {
			label = "Earlier attempts"
		}
		msg = fmt.Sprintf("%s. %s may have logs; pass --retry %s to see them", strings.TrimRight(msg, "."), label, retry)
	}
	emitLogMessage(out, req, msg)
}

// followLogsCommand keeps the output format and retry when reconnecting.
// Snapshot guidance starts a text stream on the latest retry.
func followLogsCommand(req logRequest) string {
	var options []string
	if req.jsonOutput && !req.printOnce {
		options = append(options, "-o", "json")
	}
	if req.nodeSet {
		options = append(options, "--node", strconv.Itoa(req.node))
	}
	if req.attemptSet && !req.printOnce {
		options = append(options, "--retry", strconv.Itoa(req.attempt))
	}
	runID := strconv.FormatInt(req.runID, 10)
	if req.printOnce {
		return strings.Join(append([]string{airLogsCommand(req.profile, runID)}, options...), " ")
	}
	return airLogsCommand(req.profile, runID, options...)
}

// emitLogMessage writes a no-logs message as text, or as a JSONL ERROR under --json.
func emitLogMessage(out io.Writer, req logRequest, msg string) {
	if req.jsonOutput {
		printLogEvent(out, "ERROR", req.node, msg)
		return
	}
	fmt.Fprintln(out, msg)
}
