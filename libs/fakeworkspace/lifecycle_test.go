package fakeworkspace

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubBackend counts how often it is closed and answers nothing.
type stubBackend struct {
	closed   atomic.Int64
	closeErr error
}

func (b *stubBackend) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("stub backend")
}

func (b *stubBackend) Close(context.Context) error {
	b.closed.Add(1)
	return b.closeErr
}

// newRoot returns a directory to keep fakes under. The sessions are closed before it is
// removed, as Windows does not remove a directory with an open lock file.
func newRoot(t *testing.T) string {
	root := t.TempDir()
	t.Cleanup(func() { _ = CloseAll(context.WithoutCancel(t.Context())) })
	return root
}

func useStubBackend(t *testing.T) *stubBackend {
	b := &stubBackend{}
	restore := SetBackendForTesting(func(context.Context, BackendOptions) (Backend, error) {
		return b, nil
	})
	t.Cleanup(restore)
	t.Cleanup(func() { _ = CloseAll(context.WithoutCancel(t.Context())) })
	return b
}

func TestOpenSharesSessionAndAnnouncesOnce(t *testing.T) {
	useStubBackend(t)
	ctx := env.Set(t.Context(), EnvVar, "")
	ctx, stderr := cmdio.NewTestContextWithStderr(ctx)
	root := newRoot(t)

	s1, err := Open(ctx, Identity{Host: "https://my-workspace.test"}, root)
	require.NoError(t, err)
	s2, err := Open(ctx, Identity{Host: "https://MY-workspace.test/"}, root)
	require.NoError(t, err)
	assert.Same(t, s1, s2)

	assert.Equal(t, "Using fake workspace \"internal\" in place of https://my-workspace.test\n", stderr.String())
	assert.FileExists(t, filepath.Join(s1.Dir(), LockFileName))
}

func TestOpenDefaultHost(t *testing.T) {
	useStubBackend(t)
	ctx := env.Set(t.Context(), EnvVar, "")
	ctx, stderr := cmdio.NewTestContextWithStderr(ctx)

	s, err := Open(ctx, Identity{}, newRoot(t))
	require.NoError(t, err)
	assert.Equal(t, DefaultHost, s.Identity.Host)
	assert.Equal(t, "Using fake workspace \"internal\" in place of https://fake-workspace.test\n", stderr.String())
}

func TestOpenRefusedOutsideFakeMode(t *testing.T) {
	useStubBackend(t)
	ctx := cmdio.MockDiscard(t.Context())
	ctx = WithFixedMode(env.Set(ctx, EnvVar, ""))
	assert.True(t, GetMode(ctx).Enabled)

	ctx = WithFixedMode(cmdio.MockDiscard(t.Context()))
	// The mode was fixed while the variable was unset; setting it later changes nothing.
	_, err := Open(env.Set(ctx, EnvVar, ""), Identity{}, newRoot(t))
	assert.ErrorContains(t, err, "not enabled")
}

func TestCloseAllClosesEachSessionOnce(t *testing.T) {
	b := useStubBackend(t)
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	root := newRoot(t)

	_, err := Open(ctx, Identity{Host: "https://a.test"}, root)
	require.NoError(t, err)
	_, err = Open(ctx, Identity{Host: "https://b.test"}, root)
	require.NoError(t, err)

	require.NoError(t, CloseAll(ctx))
	require.NoError(t, CloseAll(ctx))
	assert.Equal(t, int64(2), b.closed.Load())

	// The lock is released: the next command opens the fake again.
	_, err = Open(ctx, Identity{Host: "https://a.test"}, root)
	require.NoError(t, err)
}

func TestCloseAllReportsSaveFailure(t *testing.T) {
	b := useStubBackend(t)
	b.closeErr = errors.New("disk full")
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))

	_, err := Open(ctx, Identity{Host: "https://a.test"}, newRoot(t))
	require.NoError(t, err)
	assert.ErrorContains(t, CloseAll(ctx), "saving the fake workspace for https://a.test: disk full")
}

func TestOpenReleasesLockWhenBackendFails(t *testing.T) {
	restore := SetBackendForTesting(func(context.Context, BackendOptions) (Backend, error) {
		return nil, errors.New("cannot start")
	})
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	root := newRoot(t)
	_, err := Open(ctx, Identity{}, root)
	assert.ErrorContains(t, err, "cannot start")
	restore()

	useStubBackend(t)
	_, err = Open(ctx, Identity{}, root)
	require.NoError(t, err)
}

func shortLockTimeout(t *testing.T) {
	prevTimeout, prevPoll := lockTimeout, lockPollInterval
	lockTimeout, lockPollInterval = 300*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { lockTimeout, lockPollInterval = prevTimeout, prevPoll })
}

const holdLockEnv = "FAKE_WORKSPACE_TEST_HOLD_LOCK"

// TestHelperHoldLock is not a test: it is the process that holds a lock for the tests below.
func TestHelperHoldLock(t *testing.T) {
	dir := os.Getenv(holdLockEnv)
	if dir == "" {
		t.Skip("helper process only")
	}
	_, err := acquireDirLock(t.Context(), dir)
	require.NoError(t, err)
	os.Stdout.WriteString("locked\n")
	time.Sleep(time.Minute)
}

// startLockHolder starts a process that locks dir and returns once it holds the lock.
func startLockHolder(t *testing.T, dir string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldLock$")
	cmd.Env = append(os.Environ(), holdLockEnv+"="+dir)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "locked\n", line)
	return cmd
}

func TestLockHeldByAnotherProcess(t *testing.T) {
	useStubBackend(t)
	shortLockTimeout(t)
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	root := newRoot(t)
	id := Identity{Host: "https://my-workspace.test"}
	dir := (&Session{Mode: GetMode(ctx), Identity: id, Root: root}).Dir()

	holder := startLockHolder(t, dir)

	start := time.Now()
	_, err := Open(ctx, id, root)
	assert.ErrorContains(t, err, "another command is using the fake workspace in "+dir)
	assert.GreaterOrEqual(t, time.Since(start), lockTimeout)

	// A process that dies without releasing the lock leaves only the file; the next
	// command takes the lock.
	require.NoError(t, holder.Process.Kill())
	_ = holder.Wait()
	_, err = Open(ctx, id, root)
	require.NoError(t, err)
}

func TestLockWaitsForRelease(t *testing.T) {
	useStubBackend(t)
	shortLockTimeout(t)
	lockTimeout = 5 * time.Second
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	root := newRoot(t)
	id := Identity{Host: "https://my-workspace.test"}
	dir := (&Session{Mode: GetMode(ctx), Identity: id, Root: root}).Dir()

	holder := startLockHolder(t, dir)
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = holder.Process.Kill()
	}()
	_, err := Open(ctx, id, root)
	require.NoError(t, err)
}

// lockHeld reports whether another open file of the lock in dir is refused, that is, whether
// some open file holds the lock.
func lockHeld(t *testing.T, dir string) bool {
	f, err := os.OpenFile(filepath.Join(dir, LockFileName), os.O_RDWR, 0)
	require.NoError(t, err)
	defer f.Close()
	err = tryLockFile(f)
	if errors.Is(err, errLockHeld) {
		return true
	}
	require.NoError(t, err)
	return false
}

// orderBackend records whether the lock was held while it was loading (started) and saving
// (closed).
type orderBackend struct {
	stubBackend
	t           *testing.T
	dir         string
	heldOnClose bool
}

func (b *orderBackend) Close(ctx context.Context) error {
	b.heldOnClose = lockHeld(b.t, b.dir)
	return nil
}

// The lock covers the whole of a command's use of the world: the load when the backend
// starts, the command, and the save when it closes.
func TestLockCoversLoadAndSave(t *testing.T) {
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	root := newRoot(t)
	id := Identity{Host: "https://my-workspace.test"}
	dir := (&Session{Mode: GetMode(ctx), Identity: id, Root: root}).Dir()

	b := &orderBackend{t: t, dir: dir}
	var heldOnStart bool
	restore := SetBackendForTesting(func(context.Context, BackendOptions) (Backend, error) {
		heldOnStart = lockHeld(t, dir)
		return b, nil
	})
	defer restore()

	_, err := Open(ctx, id, root)
	require.NoError(t, err)
	require.NoError(t, CloseAll(ctx))

	assert.True(t, heldOnStart, "lock not held while the backend loads")
	assert.True(t, b.heldOnClose, "lock not held while the backend saves")
	assert.False(t, lockHeld(t, dir), "lock still held after close")
}

func TestOpenNormalizesHost(t *testing.T) {
	useStubBackend(t)
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	var got BackendOptions
	t.Cleanup(SetBackendForTesting(func(_ context.Context, opts BackendOptions) (Backend, error) {
		got = opts
		return &stubBackend{}, nil
	}))

	s, err := Open(ctx, Identity{Host: "My-Workspace.test/"}, newRoot(t))
	require.NoError(t, err)
	assert.Equal(t, "https://my-workspace.test", s.Identity.Host)
	assert.Equal(t, "https://my-workspace.test", got.Identity.Host)

	_, err = Open(ctx, Identity{Host: "https://"}, newRoot(t))
	assert.ErrorContains(t, err, "invalid host")
}

func TestLockHeldByParentCommand(t *testing.T) {
	useStubBackend(t)
	shortLockTimeout(t)
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	ctx = env.Set(ctx, HostEnvVar, "https://my-workspace.test")
	root := newRoot(t)
	id := Identity{Host: "https://my-workspace.test"}
	dir := (&Session{Mode: GetMode(ctx), Identity: id, Root: root}).Dir()

	startLockHolder(t, dir)
	_, err := Open(ctx, id, root)
	assert.ErrorContains(t, err, "likely the one that started this one")
}

func TestOpenWritesGitIgnore(t *testing.T) {
	useStubBackend(t)
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))

	root := newRoot(t)
	_, err := Open(ctx, Identity{Host: "https://a.test"}, root)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(root, ".databricks", ".gitignore"))
	require.NoError(t, err)
	assert.Equal(t, "*\n", string(data))

	// An existing file is left as it is.
	root = newRoot(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".databricks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".databricks", ".gitignore"), []byte("custom\n"), 0o644))
	_, err = Open(ctx, Identity{Host: "https://a.test"}, root)
	require.NoError(t, err)
	data, err = os.ReadFile(filepath.Join(root, ".databricks", ".gitignore"))
	require.NoError(t, err)
	assert.Equal(t, "custom\n", string(data))
}

func TestIsFakeConfig(t *testing.T) {
	useStubBackend(t)
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	s, err := Open(ctx, Identity{Host: "https://a.test"}, newRoot(t))
	require.NoError(t, err)

	cfg := s.NewConfig()
	assert.True(t, IsFakeConfig(cfg))
	require.NoError(t, cfg.EnsureResolved())
	assert.True(t, IsFakeConfig(cfg), "still fake once resolved")

	unusable, err := UnusableHostConfig("${var.host}")
	require.NoError(t, err)
	assert.True(t, IsFakeConfig(unusable))

	assert.False(t, IsFakeConfig(nil))
	assert.False(t, IsFakeConfig(&config.Config{Host: "https://a.test", Token: "dapi-real"}))
	// The dummy token alone is not enough: default loaders read the environment and profiles.
	assert.False(t, IsFakeConfig(&config.Config{Host: "https://a.test", Token: DummyToken}))
}

// okBackend answers every request at once with an empty JSON object.
type okBackend struct {
	stubBackend
	requests atomic.Int64
}

func (b *okBackend) RoundTrip(req *http.Request) (*http.Response, error) {
	b.requests.Add(1)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader("{}")),
		Request:    req,
	}, nil
}

// A client of a fake is not rate-limited: the SDK's default of 15 requests a second would make
// these 200 requests take some 13 seconds.
func TestFakeClientIsNotRateLimited(t *testing.T) {
	b := &okBackend{}
	t.Cleanup(SetBackendForTesting(func(context.Context, BackendOptions) (Backend, error) {
		return b, nil
	}))
	ctx := cmdio.MockDiscard(env.Set(t.Context(), EnvVar, ""))
	s, err := Open(ctx, Identity{Host: "https://a.test"}, newRoot(t))
	require.NoError(t, err)

	api, err := client.New(s.NewConfig())
	require.NoError(t, err)

	const n = 200
	start := time.Now()
	for range n {
		var out map[string]any
		require.NoError(t, api.Do(ctx, http.MethodGet, "/api/2.0/clusters/list", nil, nil, nil, &out))
	}
	elapsed := time.Since(start)
	assert.Equal(t, int64(n), b.requests.Load())
	assert.Less(t, elapsed, 2*time.Second, "%d requests took %s", n, elapsed)
}
