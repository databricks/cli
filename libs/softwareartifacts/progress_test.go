package softwareartifacts

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/google/go-containerregistry/pkg/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgressLine(t *testing.T) {
	for _, tt := range []struct {
		phase    progressPhase
		exported int64
		pushed   int64
		total    int64
		want     string
	}{
		{phase: phaseWait, want: "Waiting for the source"},
		{phase: phaseExport, exported: 1500, want: "Exported 1.5 kB"},
		{phase: phaseExport, exported: 2_500_000, want: "Exported 2.5 MB"},
		{phase: phasePush, total: 4_800_000_000, want: "Preparing the layers"},
		{phase: phasePush, pushed: 1_200_000_000, total: 4_800_000_000, want: "Pushed 1.2/4.8 GB"},
		{phase: phasePush, pushed: 300_000, total: 3_000_000_000_000, want: "Pushed 0.0/3.0 TB"},
		{phase: phasePush, pushed: 2_500_000, want: "Pushed 2.5 MB"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			assert.Equal(t, tt.want, progressLine(tt.phase, tt.exported, tt.pushed, tt.total))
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

	p.enter(phasePush)
	waitForLines(t, stderr, `^Preparing the layers$`, 1)
	// Bytes move.
	p.total.Store(4000)
	p.pushed.Add(1000)
	waitForLines(t, stderr, `^Pushed 1\.0/4\.0 kB$`, 1)
	p.pushed.Add(2000)
	waitForLines(t, stderr, `^Pushed 3\.0/4\.0 kB$`, 1)
	// No bytes move.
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
	export := dockerSaveExport(t, src.Name(), img)
	exported, err := tarball.Image(func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(export)), nil }, nil)
	require.NoError(t, err)
	total, err := pushSize(exported)
	require.NoError(t, err)
	steps := make(chan int)
	daemon := &fakeDocker{image: img, export: &gatedExport{data: export, steps: steps}}
	// The DAR test registry holds the existence checks, and then each upload, until their release. So the push stalls
	// before its first bytes, and then after them.
	checks, uploads := make(chan struct{}), make(chan struct{})
	releaseChecks := sync.OnceFunc(func() { close(checks) })
	releaseUploads := sync.OnceFunc(func() { close(uploads) })
	authorize := acceptBasic("oauthtoken", darToken)
	dar := newTestRegistry(t, func(req *http.Request) bool {
		switch req.Method {
		case http.MethodHead:
			<-checks
		case http.MethodPatch:
			<-uploads
		}
		return authorize(req)
	})
	// Cleanups run in reverse order, so these end the held requests before the test server waits for them.
	t.Cleanup(releaseUploads)
	t.Cleanup(releaseChecks)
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
	waitForLines(t, stderr, `^Preparing the layers$`, 3)
	releaseChecks()
	waitForLines(t, stderr, `^Pushed [0-9]+\.[0-9]/`+regexp.QuoteMeta(fmt.Sprintf("%.1f", float64(total)/1e3))+` kB$`, 3)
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

func TestPushSizeMatchesTheUploadToAnEmptyRegistry(t *testing.T) {
	base, err := random.Image(1024, 2)
	require.NoError(t, err)
	layers, err := base.Layers()
	require.NoError(t, err)
	repeated, err := mutate.AppendLayers(base, layers[0])
	require.NoError(t, err)
	foreign, err := random.Layer(1024, types.DockerForeignLayer)
	require.NoError(t, err)
	withForeign, err := mutate.AppendLayers(base, foreign)
	require.NoError(t, err)
	child, err := random.Image(1024, 1)
	require.NoError(t, err)
	index := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: base}, mutate.IndexAddendum{Add: mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: child})})

	for _, tt := range []struct {
		name string
		// image returns the source to push, and the registry that holds it, or nil for a local image.
		image     func(*testing.T) (remote.Taggable, *testRegistry)
		wantTotal bool
	}{
		{name: "registry image", image: func(t *testing.T) (remote.Taggable, *testRegistry) { return sourceDescriptor(t, base) }, wantTotal: true},
		{name: "registry image with a repeated layer", image: func(t *testing.T) (remote.Taggable, *testRegistry) { return sourceDescriptor(t, repeated) }, wantTotal: true},
		{name: "registry image with a foreign layer", image: func(t *testing.T) (remote.Taggable, *testRegistry) { return sourceDescriptor(t, withForeign) }, wantTotal: true},
		{name: "registry index with a nested index", image: func(t *testing.T) (remote.Taggable, *testRegistry) { return sourceDescriptor(t, index) }},
		{name: "local image", image: func(t *testing.T) (remote.Taggable, *testRegistry) { return exportedImage(t, base), nil }, wantTotal: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			image, source := tt.image(t)
			requests := func() int { return 0 }
			if source != nil {
				requests = source.requestCount
			}
			before := requests()

			total, err := pushSize(image)

			require.NoError(t, err)
			assert.Equal(t, before, requests(), "the estimate sent a request to the source registry")
			dar := newTestRegistry(t, nil)
			var uploaded atomic.Int64
			err = remote.Push(parseReference(t, dar.host+"/main.training.cuda:13.4.1"), image, remote.WithTransport(darTransport{host: dar.host, inner: remote.DefaultTransport, uploaded: &uploaded}))
			require.NoError(t, err)
			if !tt.wantTotal {
				assert.Zero(t, total)
				assert.Positive(t, uploaded.Load())
				return
			}
			assert.Equal(t, total, uploaded.Load())
		})
	}
}

func TestPushWritesProgressLinesWithoutATotalForAnIndex(t *testing.T) {
	const interval = 20 * time.Millisecond
	isolateHome(t)
	index, err := random.Index(1024, 1, 2)
	require.NoError(t, err)
	source := newTestRegistry(t, nil)
	srcRef := parseReference(t, source.host+"/"+localSource)
	require.NoError(t, remote.Push(srcRef, index))
	// The DAR test registry holds each upload until release, so the push stalls after it sends the bytes.
	uploads := make(chan struct{})
	releaseUploads := sync.OnceFunc(func() { close(uploads) })
	authorize := acceptBasic("oauthtoken", darToken)
	dar := newTestRegistry(t, func(req *http.Request) bool {
		if req.Method == http.MethodPatch {
			<-uploads
		}
		return authorize(req)
	})
	// Cleanups run in reverse order, so this one ends the held uploads before the test server waits for them.
	t.Cleanup(releaseUploads)
	n := localNames()
	n.source = srcRef.String()
	stderr := &syncBuffer{}
	done := make(chan error, 1)

	go func() {
		_, err := push(progressContext(t.Context(), stderr), srcRef, n, destination{host: dar.host, tokens: staticTokens(darToken)}, nil, interval)
		done <- err
	}()

	waitForLines(t, stderr, `^Pushed [0-9]+\.[0-9] kB$`, 3)
	releaseUploads()
	require.NoError(t, <-done)
	assert.Zero(t, countLines(stderr.lines(), regexp.MustCompile(`^Pushed .*/`)), "a line had a total")
}

func TestPushOfAFailingNestedIndexFailsWithoutAPanic(t *testing.T) {
	isolateHome(t)
	sibling, err := random.Image(1024, 1)
	require.NoError(t, err)
	child, err := random.Image(1024, 1)
	require.NoError(t, err)
	nested := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: child})
	nestedDigest, err := nested.Digest()
	require.NoError(t, err)
	index := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: sibling}, mutate.IndexAddendum{Add: nested})
	source := newTestRegistry(t, nil)
	srcRef := parseReference(t, source.host+"/"+localSource)
	require.NoError(t, remote.Push(srcRef, index))
	// DAR rejects the nested index while an upload of the sibling image is in flight. The push then returns before
	// the upload ends, and remote.WithProgress sent on its closed channel when the upload failed.
	uploading := make(chan struct{})
	startUpload := sync.OnceFunc(func() { close(uploading) })
	uploadEnded := make(chan struct{}, 16)
	inner := registry.New()
	dar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodPatch:
			// The server sees that the client went away only after it reads the body.
			_, _ = io.Copy(io.Discard, req.Body)
			startUpload()
			<-req.Context().Done()
			uploadEnded <- struct{}{}
		case req.Method == http.MethodHead && strings.HasSuffix(req.URL.Path, "/manifests/"+nestedDigest.String()):
			select {
			case <-uploading:
			case <-time.After(10 * time.Second):
				t.Error("no upload started")
			}
			w.WriteHeader(http.StatusBadRequest)
		default:
			inner.ServeHTTP(w, req)
		}
	}))
	t.Cleanup(dar.Close)
	darHost := dar.Listener.Addr().String()

	_, err = push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: darHost, tokens: staticTokens(darToken)}, nil, time.Millisecond)

	require.ErrorContains(t, err, "push image "+darHost+"/main.training.cuda:13.4.1: ")
	transportErr, ok := errors.AsType[*transport.Error](err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, http.StatusBadRequest, transportErr.StatusCode)
	select {
	case <-uploadEnded:
	case <-time.After(10 * time.Second):
		t.Fatal("the upload did not end after the push returned")
	}
	// The failed upload returns on the client a moment after the server sees its end.
	time.Sleep(100 * time.Millisecond)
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

// sourceDescriptor pushes image to a new test registry and reads it back, as an import reads a registry source.
func sourceDescriptor(t *testing.T, image remote.Taggable) (*remote.Descriptor, *testRegistry) {
	source := newTestRegistry(t, nil)
	ref := parseReference(t, source.host+"/"+localSource)
	require.NoError(t, remote.Push(ref, image))
	desc, err := remote.Get(ref)
	require.NoError(t, err)
	return desc, source
}

// exportedImage reads img from a docker save export on disk, as an import reads a local image.
func exportedImage(t *testing.T, img v1.Image) v1.Image {
	path := filepath.Join(t.TempDir(), "export.tar")
	require.NoError(t, os.WriteFile(path, dockerSaveExport(t, localSource, img), 0o600))
	exported, err := tarball.ImageFromPath(path, nil)
	require.NoError(t, err)
	return exported
}

// dockerSaveExport writes img as docker save does, with uncompressed layers.
func dockerSaveExport(t *testing.T, tag string, img v1.Image) []byte {
	var export bytes.Buffer
	archive := tar.NewWriter(&export)
	add := func(name string, data []byte) {
		require.NoError(t, archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}))
		_, err := archive.Write(data)
		require.NoError(t, err)
	}
	config, err := img.RawConfigFile()
	require.NoError(t, err)
	add("config.json", config)
	layers, err := img.Layers()
	require.NoError(t, err)
	descriptor := tarball.Descriptor{Config: "config.json", RepoTags: []string{tag}}
	for i, layer := range layers {
		uncompressed, err := layer.Uncompressed()
		require.NoError(t, err)
		data, err := io.ReadAll(uncompressed)
		require.NoError(t, err)
		require.NoError(t, uncompressed.Close())
		name := fmt.Sprintf("layer%d.tar", i)
		add(name, data)
		descriptor.Layers = append(descriptor.Layers, name)
	}
	manifest, err := json.Marshal(tarball.Manifest{descriptor})
	require.NoError(t, err)
	add("manifest.json", manifest)
	require.NoError(t, archive.Close())
	return export.Bytes()
}
