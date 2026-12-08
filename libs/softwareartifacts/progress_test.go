package softwareartifacts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgressLine(t *testing.T) {
	for _, tt := range []struct {
		phase    progressPhase
		exported int64
		pushed   v1.Update
		want     string
	}{
		{phase: phaseWait, want: "Waiting for the source"},
		{phase: phaseExport, exported: 1500, want: "Exported 1.5 kB"},
		{phase: phaseExport, exported: 2_500_000, want: "Exported 2.5 MB"},
		{phase: phasePush, want: "Pushed 0.0 kB"},
		{phase: phasePush, pushed: v1.Update{Complete: 1_200_000_000, Total: 4_800_000_000}, want: "Pushed 1.2/4.8 GB"},
		{phase: phasePush, pushed: v1.Update{Complete: 300_000, Total: 3_000_000_000_000}, want: "Pushed 0.0/3.0 TB"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			assert.Equal(t, tt.want, progressLine(tt.phase, tt.exported, tt.pushed))
		})
	}
}

func TestProgressWritesOneLinePerIntervalUntilStop(t *testing.T) {
	const interval = 20 * time.Millisecond
	stderr := &syncBuffer{}
	ctx := progressContext(t.Context(), stderr)
	goroutines := runtime.NumGoroutine()
	start := time.Now()
	p := startProgress(ctx, interval)

	// Bytes move.
	p.enter(phasePush)
	p.updates <- v1.Update{Complete: 1000, Total: 4000}
	waitForLines(t, stderr, `^Pushed 1\.0/4\.0 kB$`, 1)
	p.updates <- v1.Update{Complete: 3000, Total: 4000}
	waitForLines(t, stderr, `^Pushed 3\.0/4\.0 kB$`, 1)
	// The push fails, as remote.Push reports it, and then no bytes move.
	p.updates <- v1.Update{Error: errors.New("upload failed")}
	close(p.updates)
	waitForLines(t, stderr, `^Pushed 3\.0/4\.0 kB$`, 4)
	p.stop()
	elapsed := time.Since(start)

	lines := stderr.lines()
	assert.LessOrEqual(t, len(lines), int(elapsed/interval), "more than one line per interval")
	assert.Equal(t, "Pushed 3.0/4.0 kB", lines[len(lines)-1])
	time.Sleep(5 * interval)
	assert.Equal(t, lines, stderr.lines(), "a line came after stop")
	// The goroutine can still run for a moment after stop. assert.Eventually would add a goroutine of its own.
	for deadline := time.Now().Add(10 * time.Second); runtime.NumGoroutine() > goroutines && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	assert.LessOrEqual(t, runtime.NumGoroutine(), goroutines, "a goroutine was left")
}

func TestPushWritesProgressLinesDuringTheExportAndThePush(t *testing.T) {
	const interval = 20 * time.Millisecond
	isolateHome(t)
	isolateTempDir(t)
	src := parseReference(t, localSource)
	img := platformImage(t, v1.Platform{OS: "linux", Architecture: "amd64"})
	var export bytes.Buffer
	require.NoError(t, tarball.Write(src, img, &export))
	steps := make(chan int)
	daemon := &fakeDocker{image: img, export: &gatedExport{data: export.Bytes(), steps: steps}}
	// The DAR test registry holds each upload until release, so the push stalls.
	release := make(chan struct{})
	releaseUploads := sync.OnceFunc(func() { close(release) })
	authorize := acceptBasic("oauthtoken", darToken)
	dar := newTestRegistry(t, func(req *http.Request) bool {
		if req.Method == http.MethodPatch {
			<-release
		}
		return authorize(req)
	})
	// Cleanups run in reverse order, so this one ends the held uploads before the test server waits for them.
	t.Cleanup(releaseUploads)
	stderr := &syncBuffer{}
	ctx := progressContext(t.Context(), stderr)
	done := make(chan error, 1)

	go func() {
		_, err := push(ctx, src, localNames(), destination{host: dar.host, tokens: staticTokens(darToken)}, &localStore{client: daemon}, interval)
		done <- err
	}()

	sendStep(t, steps, 1000)
	waitForLines(t, stderr, `^Exported 1\.0 kB$`, 1)
	sendStep(t, steps, 1000)
	waitForLines(t, stderr, `^Exported 2\.0 kB$`, 1)
	// The export stalls.
	waitForLines(t, stderr, `^Exported 2\.0 kB$`, 3)
	close(steps)
	// The push stalls after it sends the bytes of its first uploads.
	waitForLines(t, stderr, `^Pushed [0-9]+\.[0-9]/[0-9]+\.[0-9] kB$`, 3)
	releaseUploads()
	require.NoError(t, <-done)

	lines := stderr.lines()
	time.Sleep(5 * interval)
	assert.Equal(t, lines, stderr.lines(), "a line came after the import returned")
}

func TestPushStopsProgressLinesOnEveryReturn(t *testing.T) {
	for _, tt := range []struct {
		name   string
		newDAR func(*testing.T) string
		store  func(*testing.T, context.CancelCauseFunc) *localStore
	}{
		{
			name:   "registry import succeeds",
			newDAR: func(t *testing.T) string { return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host },
			store:  func(*testing.T, context.CancelCauseFunc) *localStore { return nil },
		},
		{
			name:   "push fails",
			newDAR: func(t *testing.T) string { return newRejectingRegistry(t, http.StatusForbidden) },
			store:  func(*testing.T, context.CancelCauseFunc) *localStore { return nil },
		},
		{
			name:   "inspect fails",
			newDAR: func(*testing.T) string { return "dar.invalid" },
			store: func(*testing.T, context.CancelCauseFunc) *localStore {
				return &localStore{client: &fakeDocker{inspectErr: errors.New("the daemon broke")}}
			},
		},
		{
			name:   "context is canceled during the export",
			newDAR: func(*testing.T) string { return "dar.invalid" },
			store: func(t *testing.T, cancel context.CancelCauseFunc) *localStore {
				img, err := random.Image(1024, 1)
				require.NoError(t, err)
				return &localStore{client: &fakeDocker{image: img, export: &cancelingExport{cancel: cancel, dir: t.TempDir()}}}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const interval = time.Millisecond
			isolateHome(t)
			isolateTempDir(t)
			source := newTestRegistry(t, nil)
			img, err := random.Image(1024, 1)
			require.NoError(t, err)
			srcRef := parseReference(t, source.host+"/"+localSource)
			require.NoError(t, remote.Push(srcRef, img))
			stderr := &syncBuffer{}
			ctx, cancel := context.WithCancelCause(progressContext(t.Context(), stderr))
			defer cancel(nil)

			_, _ = push(ctx, srcRef, localNames(), destination{host: tt.newDAR(t), tokens: staticTokens(darToken)}, tt.store(t, cancel), interval)

			lines := stderr.lines()
			time.Sleep(20 * interval)
			assert.Equal(t, lines, stderr.lines(), "a line came after the import returned")
		})
	}
}

// gatedExport is an export that delivers the number of bytes of each value on steps, and the rest when steps closes.
type gatedExport struct {
	data    []byte
	steps   chan int
	allowed int
}

func (e *gatedExport) Read(b []byte) (int, error) {
	if len(e.data) == 0 {
		return 0, io.EOF
	}
	if e.allowed == 0 {
		n, ok := <-e.steps
		if !ok {
			n = len(e.data)
		}
		e.allowed = n
	}
	n := copy(b[:min(len(b), e.allowed)], e.data)
	e.data = e.data[n:]
	e.allowed -= n
	return n, nil
}

func sendStep(t *testing.T, steps chan<- int, n int) {
	select {
	case steps <- n:
	case <-time.After(10 * time.Second):
		t.Fatal("the export did not read")
	}
}

// syncBuffer is a stderr that the progress goroutine and the test use at the same time.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimSuffix(b.buf.String(), "\n"), "\n")
}

func progressContext(ctx context.Context, stderr io.Writer) context.Context {
	return cmdio.InContext(ctx, cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, stderr, cmdio.TestOptions{}))
}

// waitForLines waits until at least n lines of stderr match pattern.
func waitForLines(t *testing.T, stderr *syncBuffer, pattern string, n int) {
	line := regexp.MustCompile(pattern)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		lines := stderr.lines()
		assert.GreaterOrEqual(c, countLines(lines, line), n, "want lines that match %s in:\n%s", pattern, strings.Join(lines, "\n"))
	}, 10*time.Second, time.Millisecond)
}

func countLines(lines []string, pattern *regexp.Regexp) int {
	matches := 0
	for _, line := range lines {
		if pattern.MatchString(line) {
			matches++
		}
	}
	return matches
}
