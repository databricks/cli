package cmdiotest

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu/pipeterm"
)

// responderPoll is how often the responder reads the program's output for new
// queries. A query is answered within a poll of being written.
const responderPoll = 5 * time.Millisecond

// responder writes the replies to the queries a program has written, in the order
// they were written. Each batch waits for the one before it, so replies never
// overtake each other even when their timers fire together.
type responder struct {
	cfg *Responder
	pt  *pipeterm.Session
	// returned is closed when the program returns; with cfg.AfterReturn the replies
	// wait for it.
	returned <-chan struct{}

	// mu guards answered, last and the scheduling of a batch.
	mu sync.Mutex
	// answered is how many queries in the output have been scheduled for a reply.
	answered int
	// last is closed once the most recent batch has been written.
	last chan struct{}
	// pending counts the batches not yet written.
	pending sync.WaitGroup
}

func newResponder(pt *pipeterm.Session, cfg *Responder, returned <-chan struct{}) *responder {
	return &responder{cfg: cfg, pt: pt, returned: returned}
}

// run schedules replies for the queries the program writes until stop is closed.
func (r *responder) run(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-time.After(responderPoll):
			r.schedule()
		}
	}
}

// schedule queues a reply for every query not yet answered.
func (r *responder) schedule() {
	r.mu.Lock()
	defer r.mu.Unlock()
	queries := queriesOf(r.pt.Raw())
	if len(queries) <= r.answered {
		return
	}
	var batch strings.Builder
	for _, q := range queries[r.answered:] {
		reply, ok := r.cfg.Replies[q]
		if !ok {
			reply = defaultReply(q)
		}
		batch.WriteString(reply)
	}
	r.answered = len(queries)
	if batch.Len() == 0 {
		return
	}
	prev, done := r.last, make(chan struct{})
	r.last = done
	r.pending.Add(1)
	reply := batch.String()
	write := func() {
		defer r.pending.Done()
		defer close(done)
		if prev != nil {
			<-prev
		}
		_, _ = r.pt.Write([]byte(reply))
	}
	if !r.cfg.AfterReturn {
		time.AfterFunc(r.cfg.Delay, write)
		return
	}
	go func() {
		<-r.returned
		time.Sleep(r.cfg.Delay)
		write()
	}()
}

// waitAnswered blocks until every query written so far has been answered, and its
// reply written to the program's input.
func (r *responder) waitAnswered(t *testing.T) {
	t.Helper()
	r.schedule()
	r.mu.Lock()
	last := r.last
	r.mu.Unlock()
	if last == nil {
		return
	}
	select {
	case <-last:
	case <-time.After(defaultWait):
		t.Fatalf("WaitForReplies: replies not written within %s", defaultWait)
	}
}

// finish schedules the replies still owed and waits until they are all written.
// It runs once the program has returned, before its input is read.
func (r *responder) finish() {
	r.schedule()
	r.pending.Wait()
}

// defaultWait bounds how long a test waits for a reply to be written.
const defaultWait = 5 * time.Second

// defaultReply returns the reply a typical xterm-compatible terminal sends for a
// query name, or "" for an unknown one: DECRQM modes are reported as "reset", the
// kitty keyboard flags as 0, the foreground as white, the background as black and
// the cursor position as the top-left corner.
func defaultReply(query string) string {
	if mode, ok := strings.CutPrefix(query, "DECRQM ?"); ok {
		return "\x1b[?" + mode + ";2$y"
	}
	switch query {
	case "kitty-keyboard-flags":
		return "\x1b[?0u"
	// OSC 10 and OSC 11 are the foreground and background color queries.
	case "OSC 10":
		return "\x1b]10;rgb:ffff/ffff/ffff\x1b\\"
	case "OSC 11":
		return "\x1b]11;rgb:0000/0000/0000\x1b\\"
	case "CPR":
		return "\x1b[1;1R"
	case "DA1":
		return "\x1b[?62;22c"
	}
	return ""
}
