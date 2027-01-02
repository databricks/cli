// Package openssh inspects the local OpenSSH client: which version it is and which key
// exchange algorithms it was built with.
package openssh

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/process"
)

// The post-quantum hybrid key exchanges the probe looks for. The names are the ones
// `ssh -Q kex` prints.
const (
	// Available since OpenSSH 9.9.
	KexMLKEM768X25519 = "mlkem768x25519-sha256"
	// Available since OpenSSH 8.5 and the default since 9.0.
	KexSNTRUP761X25519 = "sntrup761x25519-sha512@openssh.com"
)

// probeTimeout bounds the whole probe: both ssh invocations run at once and share it. Both
// return at once on a healthy machine. It is a variable so tests can shorten it.
var probeTimeout = 5 * time.Second

// collectGrace bounds how long Collect waits for observations that are still running. A healthy
// ssh answers in milliseconds, so a command that ends right after starting the probe still gets
// its result, while a hanging ssh holds the command up by this much at most. It is a variable
// so tests can shorten it.
var collectGrace = 500 * time.Millisecond

// maxOutputBytes bounds the output kept from one ssh invocation. Both outputs are a few hundred
// bytes; a wrapper that prints far more is broken, and its output is not worth the memory.
const maxOutputBytes = 64 * 1024

// errOutputTooLarge is returned for an ssh invocation that printed more than maxOutputBytes.
var errOutputTooLarge = fmt.Errorf("output exceeds %d bytes", maxOutputBytes)

// versionRegexp matches the version line of `ssh -V`, e.g. "OpenSSH_9.6p1 Ubuntu-3ubuntu13.20,
// OpenSSL 3.0.13 30 Jan 2024" or "OpenSSH_for_Windows_9.5p1, LibreSSL 3.8.2". The line need not
// be the first: ssh can print warnings before it.
var versionRegexp = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?m)^OpenSSH(?:_for_Windows)?_(\d+\.\d+(?:p\d+)?)`)
})

// Client is what the local ssh client on PATH reported. Each observation is independent: one
// failing leaves only its own field empty.
type Client struct {
	// Version is the OpenSSH version from `ssh -V`, e.g. "9.6p1". Empty when ssh could not be
	// run or its output names no OpenSSH version (another ssh implementation).
	Version string

	// Kex is the list `ssh -Q kex` printed, or nil when it could not be read: no ssh, a
	// failure, or a client too old for -Q. A version alone does not say which algorithms a
	// build has, so the list is read rather than inferred.
	Kex []string
}

// SupportsKex reports whether ssh lists the key exchange algorithm, and whether the list was
// available at all.
func (c Client) SupportsKex(name string) (supported, known bool) {
	if c.Kex == nil {
		return false, false
	}
	return slices.Contains(c.Kex, name), true
}

// probeWaitDelay bounds how long a run waits for the output of ssh once ssh has exited or the
// probe has been stopped. ssh on PATH can be a wrapper whose child inherits the output and keeps
// it open, and without this bound the wait would outlast probeTimeout.
const probeWaitDelay = time.Second

// runSSH runs ssh with args and returns its output. With combined set it returns stdout and
// stderr together, which `ssh -V` needs because it prints to stderr; otherwise only stdout.
// It is a variable so tests can stub it.
var runSSH = func(ctx context.Context, combined bool, args ...string) ([]byte, error) {
	return runCommand(ctx, "ssh", combined, args...)
}

// runCommand runs name with args and returns its output, as runSSH describes. The command runs
// in a process group of its own: when ctx is done, the whole group is stopped, so a wrapper's
// descendants do not outlive the probe (on Windows only the command itself is). The run ends at
// most probeWaitDelay after ctx is done, even when a descendant keeps the output open. Output
// past maxOutputBytes fails the run rather than growing the buffer.
func runCommand(ctx context.Context, name string, combined bool, args ...string) ([]byte, error) {
	out := &limitedBuffer{limit: maxOutputBytes}
	// Stderr is never kept unbounded: it is either part of the output or dropped.
	stderr := io.Discard
	if combined {
		// The same writer for both makes exec use a single pipe, so writes never overlap.
		stderr = out
	}
	_, err := process.Background(ctx, append([]string{name}, args...),
		process.WithProcessGroup(),
		// After WithProcessGroup, which sets a longer delay meant for build tools.
		process.WithWaitDelay(probeWaitDelay),
		process.WithStdoutWriter(out),
		process.WithStderrWriter(stderr),
	)
	if out.exceeded {
		return nil, errOutputTooLarge
	}
	if err != nil {
		return nil, err
	}
	return out.buf.Bytes(), nil
}

// limitedBuffer keeps a command's output up to limit bytes. A write past the limit fails, which
// makes exec close the pipe, so a command that keeps printing is cut off at once instead of
// running into the timeout. It is not safe for concurrent use; exec writes from one goroutine
// per pipe.
type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.exceeded || b.buf.Len()+len(p) > b.limit {
		b.exceeded = true
		return 0, errOutputTooLarge
	}
	return b.buf.Write(p)
}

// Probe is a probe of the local ssh client running in the background.
type Probe struct {
	cancel context.CancelFunc

	// mu guards observed, which each probe goroutine writes one field of when it finishes.
	mu       sync.Mutex
	observed Client

	// wg tracks the probe goroutines; done is closed once both have finished.
	wg   sync.WaitGroup
	done chan struct{}
}

// Start runs `ssh -V` and `ssh -Q kex` against the ssh client on PATH in the background, at the
// same time and under one timeout. Start it early, so that it has finished by the time the
// result is needed; Collect waits for it collectGrace at most. Failures are logged at debug
// level and leave the matching field empty. Output is always captured, never passed through,
// since in proxy mode the process's stdout is the SSH channel.
func Start(ctx context.Context) *Probe {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	p := &Probe{cancel: cancel, done: make(chan struct{})}
	p.wg.Go(func() {
		out, err := runSSH(ctx, true, "-V")
		if err != nil {
			log.Debugf(ctx, "Failed to read the local OpenSSH version: %v", err)
			return
		}
		version := parseVersion(string(out))
		p.mu.Lock()
		defer p.mu.Unlock()
		p.observed.Version = version
	})
	p.wg.Go(func() {
		out, err := runSSH(ctx, false, "-Q", "kex")
		if err != nil {
			log.Debugf(ctx, "Failed to read the local OpenSSH key exchange algorithms: %v", err)
			return
		}
		kex := parseKex(string(out))
		p.mu.Lock()
		defer p.mu.Unlock()
		p.observed.Kex = kex
	})
	go func() {
		p.wg.Wait()
		close(p.done)
	}()
	return p
}

// Collect returns what the probe has observed and stops whatever is still running. It waits for
// unfinished observations collectGrace at most, so a slow or hanging ssh does not hold up the
// command; an observation that had not finished by then is left empty, like a failed one.
func (p *Probe) Collect() Client {
	timer := time.NewTimer(collectGrace) //nolint:forbidigo // collectGrace bounds a hanging local ssh process
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
	}
	p.cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.observed
}

// parseVersion returns the OpenSSH version in `ssh -V` output, or "" if there is none.
func parseVersion(out string) string {
	m := versionRegexp().FindStringSubmatch(out)
	if m == nil {
		return ""
	}
	return m[1]
}

// parseKex returns the algorithms in `ssh -Q kex` output, one per line. The result is non-nil
// even when the output is empty: the list was read, it just names nothing.
func parseKex(out string) []string {
	kex := []string{} //nolint:gocritic // Non-nil on purpose: nil means the list could not be read.
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if line != "" {
			kex = append(kex, line)
		}
	}
	return kex
}
