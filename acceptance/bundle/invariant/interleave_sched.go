package invariant

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A schedule says in which order two commands, 0 and 1, take their steps: segment i lets command
// segs[i].cmd take segs[i].steps steps (-1: all it has left), then the turn passes to segment i+1.
// A step is one request to the workspace that isStep counts; the requests isStep leaves out run in
// the turn of their command too, but don't use up its steps, so they are never a point where the
// other command can run. A command that finished gives up the rest of its segments.
type schedule []segment

type segment struct {
	cmd   int
	steps int
}

func (s schedule) String() string {
	parts := make([]string, len(s))
	for i, seg := range s {
		n := "*"
		if seg.steps >= 0 {
			n = strconv.Itoa(seg.steps)
		}
		parts[i] = fmt.Sprintf("%c%s", 'A'+seg.cmd, n)
	}
	return strings.Join(parts, ".")
}

// stepRecord is one request a command sent, in the order the scheduler let them through.
type stepRecord struct {
	cmd    int
	step   bool
	method string
	path   string
	status int
}

func (r stepRecord) String() string {
	mark := " "
	if r.step {
		mark = "*"
	}
	return fmt.Sprintf("%c%s %s %s -> %d", 'A'+r.cmd, mark, r.method, r.path, r.status)
}

// scheduler is a deterministic scheduler for two commands that share a workspace: each command's
// requests go through gate(cmd), which holds a request until the schedule gives its command the
// turn. The workspace handles a request whole in RoundTrip (the in-memory server), so the
// workspace sees the commands' requests in exactly the scheduled order. Within a command only one
// request is in flight at a time.
type scheduler struct {
	mu    sync.Mutex
	cond  *sync.Cond
	segs  schedule
	cur   int
	used  int
	done  [2]bool
	steps [2]int
	log   []stepRecord
	// stall is how long a command may wait for the turn while its owner makes no progress
	// before the scheduler gives up on the owner's turn: the owner waits for something other
	// than the workspace, such as the other command, which the schedule can't express.
	stall      time.Duration
	lastChange time.Time
	stalls     int
	// observe is called with each request and its response under the scheduler's lock, in the
	// order the workspace handled them.
	observe func(cmd int, req *http.Request, resp *http.Response)
}

func newScheduler(segs schedule) *scheduler {
	s := &scheduler{segs: segs, stall: 20 * time.Second, lastChange: time.Now()}
	s.cond = sync.NewCond(&s.mu)
	s.skipFinished()
	return s
}

// turn reports whose turn it is, or -1 once the schedule is used up.
func (s *scheduler) turn() int {
	if s.cur >= len(s.segs) {
		return -1
	}
	return s.segs[s.cur].cmd
}

// skipFinished moves past segments whose command is done or whose steps are used up.
func (s *scheduler) skipFinished() {
	for s.cur < len(s.segs) {
		seg := s.segs[s.cur]
		if s.done[seg.cmd] || (seg.steps >= 0 && s.used >= seg.steps) {
			s.cur++
			s.used = 0
			continue
		}
		return
	}
}

func (s *scheduler) acquire(cmd int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		t := s.turn()
		if t == cmd || t == -1 {
			return
		}
		if time.Since(s.lastChange) > s.stall {
			// The owner of the turn sends nothing: give its turn up rather than deadlock.
			s.stalls++
			s.cur++
			s.used = 0
			s.skipFinished()
			s.lastChange = time.Now()
			s.cond.Broadcast()
			continue
		}
		s.waitWithTimeout()
	}
}

// waitWithTimeout waits for a broadcast, or at most 100ms, so acquire can notice a stall.
func (s *scheduler) waitWithTimeout() {
	timer := time.AfterFunc(100*time.Millisecond, func() {
		s.mu.Lock()
		s.cond.Broadcast()
		s.mu.Unlock()
	})
	s.cond.Wait()
	timer.Stop()
}

func (s *scheduler) release(cmd int, rec stepRecord, req *http.Request, resp *http.Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, rec)
	if s.observe != nil {
		s.observe(cmd, req, resp)
	}
	if rec.step {
		s.steps[cmd]++
		if s.turn() == cmd {
			s.used++
		}
	}
	s.skipFinished()
	s.lastChange = time.Now()
	s.cond.Broadcast()
}

// finish records that cmd returned, which passes its turn on.
func (s *scheduler) finish(cmd int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done[cmd] = true
	s.skipFinished()
	s.lastChange = time.Now()
	s.cond.Broadcast()
}

func (s *scheduler) records() []stepRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]stepRecord(nil), s.log...)
}

// gate returns the transport wrapper for command cmd.
func (s *scheduler) gate(cmd int, isStep func(*http.Request) bool) func(http.RoundTripper) http.RoundTripper {
	return func(next http.RoundTripper) http.RoundTripper {
		return &gateTransport{s: s, cmd: cmd, next: next, isStep: isStep}
	}
}

type gateTransport struct {
	s      *scheduler
	cmd    int
	next   http.RoundTripper
	isStep func(*http.Request) bool
	// mu keeps one request of the command in flight, so that the order of its requests is the order
	// the scheduler let them through.
	mu sync.Mutex
}

func (g *gateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if req.Body != nil && req.Body != http.NoBody {
		body, err := io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	}
	g.s.acquire(g.cmd)
	resp, err := g.next.RoundTrip(req)
	rec := stepRecord{cmd: g.cmd, step: g.isStep(req), method: req.Method, path: req.URL.Path}
	if resp != nil {
		rec.status = resp.StatusCode
	}
	g.s.release(g.cmd, rec, req, resp)
	return resp, err
}
