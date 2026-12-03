package client

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"

	"github.com/BurntSushi/toml"
	"github.com/databricks/cli/experimental/ssh/internal/agentlauncher"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	serverlessRuntime = dbr.Environment{IsDbr: true, Version: "client.4.9"}
	dedicatedRuntime  = dbr.Environment{IsDbr: true, Version: "16.4"}
)

func TestPrependPath(t *testing.T) {
	t.Setenv("PATH", strings.Join([]string{"/a", "/b"}, string(os.PathListSeparator)))
	prependPath(t.Context(), "/b") // existing entry moves to the front (deduped)
	assert.Equal(t, []string{"/b", "/a"}, filepath.SplitList(os.Getenv("PATH")))
	prependPath(t.Context(), "/new")
	assert.Equal(t, []string{"/new", "/b", "/a"}, filepath.SplitList(os.Getenv("PATH")))
	prependPath(t.Context(), "/a") // a deeper existing entry also moves to the front (deduped)
	assert.Equal(t, []string{"/a", "/new", "/b"}, filepath.SplitList(os.Getenv("PATH")))
}

func TestRemovePath(t *testing.T) {
	t.Setenv("PATH", strings.Join([]string{"/a", "/b", "/a"}, string(os.PathListSeparator)))
	removePath(t.Context(), "/a")
	assert.Equal(t, []string{"/b"}, filepath.SplitList(os.Getenv("PATH")))
}

func TestAcquireSetupLock(t *testing.T) {
	home := t.TempDir()
	lockPath := filepath.Join(home, agentRootDir, setupLockName)

	// Acquire creates the sentinel; release removes it.
	unlock, err := acquireSetupLock(t.Context(), home)
	require.NoError(t, err)
	_, statErr := os.Stat(lockPath)
	require.NoError(t, statErr, "lock sentinel should exist while held")
	unlock()
	_, statErr = os.Stat(lockPath)
	assert.ErrorIs(t, statErr, fs.ErrNotExist, "lock sentinel should be gone after release")

	// A lock left behind by a dead process is reclaimed once stale, not waited on
	// forever.
	require.NoError(t, os.WriteFile(lockPath, nil, 0o644))
	stale := time.Now().Add(-2 * setupLockStaleAfter)
	require.NoError(t, os.Chtimes(lockPath, stale, stale))
	unlock2, err := acquireSetupLock(t.Context(), home)
	require.NoError(t, err)
	unlock2()
}

func TestNodeArchiveSpec(t *testing.T) {
	x64Spec := nodeArchiveSpec("amd64")
	assert.Contains(t, x64Spec.archiveURL, "nodejs.org/dist")
	assert.Equal(t, "npm", x64Spec.binaryName)
	assert.Equal(t, nodeX64LinuxChecksum, x64Spec.checksum)
	assert.Equal(t, "node", x64Spec.dirName)

	arm64Spec := nodeArchiveSpec("arm64")
	assert.Contains(t, arm64Spec.archiveURL, "nodejs.org/dist")
	assert.Equal(t, "npm", arm64Spec.binaryName)
	assert.Equal(t, nodeArm64LinuxChecksum, arm64Spec.checksum)
	assert.Equal(t, "node", arm64Spec.dirName)

	unknownSpec := nodeArchiveSpec("riscv")
	assert.Empty(t, unknownSpec.archiveURL)
	assert.Equal(t, "npm", unknownSpec.binaryName)
	assert.Empty(t, unknownSpec.checksum)
	assert.Equal(t, "node", unknownSpec.dirName)
}

func TestUvArchiveSpec(t *testing.T) {
	x64Spec := uvArchiveSpec("amd64")
	assert.Contains(t, x64Spec.archiveURL, "github.com/astral-sh/uv/releases")
	assert.Equal(t, "uv", x64Spec.binaryName)
	assert.Equal(t, uvX64LinuxChecksum, x64Spec.checksum)
	assert.Equal(t, "uv", x64Spec.dirName)

	arm64Spec := uvArchiveSpec("arm64")
	assert.Contains(t, arm64Spec.archiveURL, "github.com/astral-sh/uv/releases")
	assert.Equal(t, "uv", arm64Spec.binaryName)
	assert.Equal(t, uvArm64LinuxChecksum, arm64Spec.checksum)
	assert.Equal(t, "uv", arm64Spec.dirName)

	unknownSpec := uvArchiveSpec("riscv")
	assert.Empty(t, unknownSpec.archiveURL)
	assert.Equal(t, "uv", unknownSpec.binaryName)
	assert.Empty(t, unknownSpec.checksum)
	assert.Equal(t, "uv", unknownSpec.dirName)
}

func TestDownloadVerified(t *testing.T) {
	payload := []byte("fake node tarball")
	sum := sha256.Sum256(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	t.Run("matching checksum writes the file", func(t *testing.T) {
		path, err := downloadVerified(t.Context(), archiveSpec{
			archiveURL: srv.URL,
			binaryName: "npm",
			checksum:   hex.EncodeToString(sum[:]),
			dirName:    "node",
		})
		require.NoError(t, err)
		defer os.Remove(path)
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, payload, got)
	})

	t.Run("mismatched checksum errors and leaves no file", func(t *testing.T) {
		_, err := downloadVerified(t.Context(), archiveSpec{
			archiveURL: srv.URL,
			binaryName: "npm",
			checksum:   strings.Repeat("0", 64),
			dirName:    "node",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "checksum mismatch")
	})
}

// tarGz returns a gzipped tar archive holding a single member at name.
func tarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}))
	_, err := tw.Write(content)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

func TestEnsureBinary(t *testing.T) {
	// ensureBinary uses unix specific tooling, and agent-shim is only intended for Linux,
	// so skip tests for Windows
	if runtime.GOOS == "windows" {
		return
	}

	t.Run("unsupported architecture errors", func(t *testing.T) {
		err := ensureBinary(t.Context(), t.TempDir(), io.Discard, nodeArchiveSpec("riscv"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported architecture")
	})

	nodeArchive := tarGz(t, "node/bin/npm", []byte("#!/bin/sh\necho npm\n"))
	nodeSum := sha256.Sum256(nodeArchive)
	uvArchive := tarGz(t, "uv/uv", []byte("#!/bin/sh\necho uv\n"))
	uvSum := sha256.Sum256(uvArchive)

	var downloads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads++
		switch r.URL.Path {
		case "/node.tar.gz":
			_, _ = w.Write(nodeArchive)
		case "/uv.tar.gz":
			_, _ = w.Write(uvArchive)
		default:
			panic("unsupported archive " + r.URL.Path)
		}
	}))
	defer srv.Close()

	home := t.TempDir()
	// Older installs: an unversioned one from a CLI before versioned installs, and a
	// previous version. Neither counts as the pinned version being installed.
	depsRoot := filepath.Join(home, agentDepsDir)
	for _, dir := range []string{"node", "node-v1"} {
		writeFakeExec(t, filepath.Join(depsRoot, dir, "bin"), "npm", ":")
	}
	for _, dir := range []string{"uv", "uv-1"} {
		writeFakeExec(t, filepath.Join(depsRoot, dir), "uv", ":")
	}
	for _, c := range []struct {
		spec       archiveSpec
		wantBinDir string
	}{
		{
			spec: archiveSpec{
				archiveURL: srv.URL + "/node.tar.gz",
				binaryName: "npm",
				checksum:   hex.EncodeToString(nodeSum[:]),
				dirName:    "node",
				version:    "v2",
				binDirName: "bin",
			}, wantBinDir: filepath.Join(home, agentDepsDir, "node-v2", "bin"),
		},
		{
			spec: archiveSpec{
				archiveURL: srv.URL + "/uv.tar.gz",
				binaryName: "uv",
				checksum:   hex.EncodeToString(uvSum[:]),
				dirName:    "uv",
				version:    "2",
			}, wantBinDir: filepath.Join(home, agentDepsDir, "uv-2"),
		},
	} {
		t.Run("downloads, extracts, and returns the bin dir ("+c.spec.binaryName+")", func(t *testing.T) {
			beforeDownloads := downloads
			err := ensureBinary(t.Context(), home, io.Discard, c.spec)
			require.NoError(t, err)
			_, err = os.Stat(filepath.Join(c.wantBinDir, c.spec.binaryName))
			require.NoError(t, err)
			assert.Equal(t, beforeDownloads+1, downloads)
		})

		t.Run("no-op when the binary is already installed ("+c.spec.binaryName+")", func(t *testing.T) {
			beforeDownloads := downloads
			err := ensureBinary(t.Context(), home, io.Discard, c.spec)
			require.NoError(t, err)
			assert.Equal(t, beforeDownloads, downloads, "an existing install must not re-download")
		})
	}
}

// writeFakeExec drops an executable POSIX shell script named name into dir.
func writeFakeExec(t *testing.T, dir, name, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755))
}

// fakeUvRecorder is the body of a stand-in `uv` that records how ensureToolchain
// invoked it (args, the UV_TOOL_* overrides, and whether the setup lock was held)
// to $FAKE_UV_LOG. It uses only shell builtins so it needs nothing on PATH.
const fakeUvRecorder = `{
  echo "args: $*"
} > "$FAKE_UV_LOG"`

func TestEnsureToolchain(t *testing.T) {
	// ensureToolchain shells out to POSIX tools and installs a Linux-only toolchain,
	// so the fake executables below only make sense off Windows.
	if runtime.GOOS == "windows" {
		return
	}

	for _, staleLock := range []bool{false, true} {
		t.Run(fmt.Sprintf("no-op when the toolchain is already present (staleLock=%v)", staleLock), func(t *testing.T) {
			home := t.TempDir()
			writeFakeExec(t, filepath.Join(home, uvToolBinDir), ugExecutable, ":")
			writeFakeExec(t, nodeArchiveSpec("amd64").binDir(home), "npm", ":")
			writeFakeExec(t, uvArchiveSpec("amd64").binDir(home), "uv", fakeUvRecorder)
			if staleLock {
				// left by a session killed mid-install
				writeFakeExec(t, filepath.Join(home, agentRootDir), setupLockName, "")
			}
			marker := filepath.Join(t.TempDir(), "uv.log")
			t.Setenv("FAKE_UV_LOG", marker)
			t.Setenv("PATH", t.TempDir())

			require.NoError(t, ensureToolchain(cmdio.MockDiscard(t.Context()), home, "amd64"))
			assert.NoFileExists(t, marker, "uv must not run when the toolchain is already present")
		})
	}

	t.Run("installs the Unity Gateway CLI via uv when uv is already present", func(t *testing.T) {
		home := t.TempDir()
		// uv and npm are present; ug is not, so only ug gets installed and no
		// download happens
		writeFakeExec(t, uvArchiveSpec("amd64").binDir(home), "uv", fakeUvRecorder)
		writeFakeExec(t, nodeArchiveSpec("amd64").binDir(home), "npm", ":")
		marker := filepath.Join(t.TempDir(), "uv.log")
		t.Setenv("FAKE_UV_LOG", marker)
		t.Setenv("PATH", t.TempDir())

		require.NoError(t, ensureToolchain(cmdio.MockDiscard(t.Context()), home, "amd64"))

		out, err := os.ReadFile(marker)
		require.NoError(t, err)
		assert.Contains(t, string(out), "tool install git+https://github.com/"+ugRepo+"@"+ugCommit)
		// The tool bin dir is prepended to PATH so the freshly installed ug is found.
		assert.Contains(t, filepath.SplitList(os.Getenv("PATH")), filepath.Join(home, uvToolBinDir))
		assert.NoFileExists(t, filepath.Join(home, agentRootDir, setupLockName), "the setup lock is released once setup finishes")
	})

	t.Run("replaces a Unity Gateway CLI from another commit with the pinned one", func(t *testing.T) {
		home := t.TempDir()
		writeFakeExec(t, uvArchiveSpec("amd64").binDir(home), "uv", fakeUvRecorder)
		writeFakeExec(t, nodeArchiveSpec("amd64").binDir(home), "npm", ":")
		// Installs from an older pin and from a CLI before installs were versioned. Both
		// put a ug on PATH, but neither is the pinned commit.
		depsRoot := filepath.Join(home, agentDepsDir)
		oldBinDirs := []string{filepath.Join(depsRoot, "uv_tools_bin"), filepath.Join(depsRoot, "uv_tools_bin-oldcommit")}
		for _, dir := range oldBinDirs {
			writeFakeExec(t, dir, ugExecutable, ":")
		}
		marker := filepath.Join(t.TempDir(), "uv.log")
		t.Setenv("FAKE_UV_LOG", marker)
		t.Setenv("PATH", strings.Join(oldBinDirs, string(os.PathListSeparator)))

		require.NoError(t, ensureToolchain(cmdio.MockDiscard(t.Context()), home, "amd64"))

		out, err := os.ReadFile(marker)
		require.NoError(t, err)
		assert.Contains(t, string(out), "tool install git+https://github.com/"+ugRepo+"@"+ugCommit)
	})

	t.Run("recheck after acquiring the lock skips a redundant install", func(t *testing.T) {
		home := t.TempDir()
		// uv is present and records if it ever installs; it must not be called once a
		// concurrent client finishes the toolchain while we wait for the lock.
		writeFakeExec(t, uvArchiveSpec("amd64").binDir(home), "uv", fakeUvRecorder)
		marker := filepath.Join(t.TempDir(), "uv.log")
		t.Setenv("FAKE_UV_LOG", marker)
		t.Setenv("PATH", t.TempDir())

		// Hold the setup lock to stand in for another client mid-install.
		unlock, err := acquireSetupLock(t.Context(), home)
		require.NoError(t, err)

		ctx := cmdio.MockDiscard(t.Context())
		done := make(chan error, 1)
		go func() { done <- ensureToolchain(ctx, home, "amd64") }()

		// The other client finishes: publish ug+npm into the PATH dir, then release
		// the lock so the waiting ensureToolchain can proceed.
		writeFakeExec(t, filepath.Join(home, uvToolBinDir), ugExecutable, ":")
		writeFakeExec(t, nodeArchiveSpec("amd64").binDir(home), "npm", ":")
		unlock()

		require.NoError(t, <-done)
		assert.NoFileExists(t, marker, "the post-lock readiness recheck must skip installing")
	})
}

func TestInjectAgentContext(t *testing.T) {
	claude, _ := agentlauncher.AgentByName("claude")
	codex, _ := agentlauncher.AgentByName("codex")

	t.Run("claude gets the context as a scratch file", func(t *testing.T) {
		home := t.TempDir()
		args, err := injectAgentContext(dbr.MockRuntime(t.Context(), serverlessRuntime), home, claude)
		require.NoError(t, err)
		require.Len(t, args, 2)
		assert.Equal(t, "--append-system-prompt-file", args[0])
		data, err := os.ReadFile(args[1])
		require.NoError(t, err)
		assert.Contains(t, string(data), "databricks ssh connect")
	})

	t.Run("codex gets the context as a TOML config override", func(t *testing.T) {
		home := t.TempDir()
		ctx := env.Set(dbr.MockRuntime(t.Context(), serverlessRuntime), workspaceHomeEnv, "/Workspace/Users/a\"b@example.com")
		args, err := injectAgentContext(ctx, home, codex)
		require.NoError(t, err)
		require.Len(t, args, 2)
		assert.Equal(t, "-c", args[0])
		// codex splits the override on the first '=' and parses the rest as TOML
		var got map[string]string
		require.NoError(t, toml.Unmarshal([]byte(args[1]), &got))
		assert.Equal(t, map[string]string{"developer_instructions": agentSystemContext("/Workspace/Users/a\"b@example.com", true)}, got)
		entries, err := os.ReadDir(home)
		require.NoError(t, err)
		assert.Empty(t, entries)
	})

	t.Run("context describes the compute the shim runs on", func(t *testing.T) {
		for _, c := range []struct {
			runtime dbr.Environment
			want    string
		}{
			{serverlessRuntime, "Databricks serverless cluster."},
			{dedicatedRuntime, "Databricks dedicated cluster."},
		} {
			home := t.TempDir()
			args, err := injectAgentContext(dbr.MockRuntime(t.Context(), c.runtime), home, claude)
			require.NoError(t, err)
			require.Len(t, args, 2)
			data, err := os.ReadFile(args[1])
			require.NoError(t, err)
			assert.Contains(t, string(data), c.want)
		}
	})
}

func TestAgentSystemContext(t *testing.T) {
	wsHome := "/Workspace/Users/me@example.com"
	for _, serverless := range []bool{true, false} {
		assert.Contains(t, agentSystemContext(wsHome, serverless), "user's Databricks workspace home directory is "+wsHome)
		assert.NotContains(t, agentSystemContext("", serverless), "user's Databricks workspace home directory")
	}

	serverless := agentSystemContext(wsHome, true)
	assert.Contains(t, serverless, "Databricks serverless cluster.")
	assert.Contains(t, serverless, "This container is ephemeral")

	dedicated := agentSystemContext(wsHome, false)
	assert.Contains(t, dedicated, "Databricks dedicated cluster.")
	assert.Contains(t, dedicated, "until the cluster restarts or terminates")
	assert.NotContains(t, dedicated, "serverless")
	assert.NotContains(t, dedicated, "ephemeral")
}

func newProbeClient(t *testing.T, host string) *databricks.WorkspaceClient {
	t.Helper()
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(&config.Config{
		Host:  host,
		Token: "test-token",
		// The fake gateway server has no /.well-known/databricks-config, so skip
		// the metadata fetch that would otherwise log a noisy resolve warning.
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}))
	require.NoError(t, err)
	return w
}

// newGatewayServer routes the model-services (v3) and legacy endpoints (v2) probe
// requests to per-API handlers, 404ing anything else (e.g. the SDK's config
// discovery). A nil handler means that API is not served (404).
func newGatewayServer(t *testing.T, modelServices, endpoints http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/2.1/unity-catalog/model-services") && modelServices != nil:
			assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
			modelServices(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/ai-gateway/v2/endpoints") && endpoints != nil:
			assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
			endpoints(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("{}"))
		}
	}))
}

// jsonHandler replies with status and body for every request it receives.
func jsonHandler(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestProbeAIGateway(t *testing.T) {
	const modelServicesBody = `{"model_services":[{"name":"model-services/system.ai.gpt-5"}]}`
	const endpointsBody = `{"endpoints":[{"name":"databricks-gpt-5"}]}`
	const emptyBody = `{}`

	t.Run("model service available: connected, legacy not probed", func(t *testing.T) {
		var legacyCalls int
		srv := newGatewayServer(t,
			jsonHandler(http.StatusOK, modelServicesBody),
			func(w http.ResponseWriter, r *http.Request) {
				legacyCalls++
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(emptyBody))
			},
		)
		defer srv.Close()
		require.NoError(t, probeAIGateway(t.Context(), newProbeClient(t, srv.URL)))
		assert.Zero(t, legacyCalls, "legacy endpoints must not be probed once a model service is found")
	})

	t.Run("model service found across pages", func(t *testing.T) {
		srv := newGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			if r.URL.Query().Get("page_token") == "" {
				_, _ = w.Write([]byte(`{"next_page_token":"cursor-1"}`))
				return
			}
			_, _ = w.Write([]byte(modelServicesBody))
		}, nil)
		defer srv.Close()
		require.NoError(t, probeAIGateway(t.Context(), newProbeClient(t, srv.URL)))
	})

	t.Run("empty model service but legacy reachable: proceeds", func(t *testing.T) {
		// v3 200-empty and v2 200-empty: both reachable, no resources → proceed (warn).
		srv := newGatewayServer(t, jsonHandler(http.StatusOK, emptyBody), jsonHandler(http.StatusOK, emptyBody))
		defer srv.Close()
		assert.NoError(t, probeAIGateway(t.Context(), newProbeClient(t, srv.URL)))
	})

	t.Run("legacy-only workspace (v3 404, v2 reachable): proceeds", func(t *testing.T) {
		srv := newGatewayServer(t,
			jsonHandler(http.StatusNotFound, `{"message":"not found"}`),
			jsonHandler(http.StatusOK, endpointsBody),
		)
		defer srv.Close()
		assert.NoError(t, probeAIGateway(t.Context(), newProbeClient(t, srv.URL)))
	})

	t.Run("auth failure (401) fails fast without probing legacy", func(t *testing.T) {
		var legacyCalls int
		srv := newGatewayServer(t,
			jsonHandler(http.StatusUnauthorized, `{"message":"unauthorized"}`),
			func(w http.ResponseWriter, r *http.Request) {
				legacyCalls++
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(endpointsBody))
			},
		)
		defer srv.Close()
		err := probeAIGateway(t.Context(), newProbeClient(t, srv.URL))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rejected the access token")
		assert.Zero(t, legacyCalls, "a definitive auth failure must not fall back to the legacy probe")
	})

	t.Run("missing OAuth scope on both paths routes to re-auth", func(t *testing.T) {
		scope := jsonHandler(http.StatusForbidden, `{"error_code":"PERMISSION_DENIED","message":"Provided OAuth token does not have required scopes: unity-catalog"}`)
		srv := newGatewayServer(t, scope, scope)
		defer srv.Close()
		err := probeAIGateway(t.Context(), newProbeClient(t, srv.URL))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing an OAuth scope")
		assert.Contains(t, err.Error(), "databricks auth login")
	})

	t.Run("plain 403 on both paths is a permission failure", func(t *testing.T) {
		forbidden := jsonHandler(http.StatusForbidden, `{"message":"forbidden"}`)
		srv := newGatewayServer(t, forbidden, forbidden)
		defer srv.Close()
		err := probeAIGateway(t.Context(), newProbeClient(t, srv.URL))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "model service access could not be verified")
	})

	t.Run("neither gateway available: not enabled", func(t *testing.T) {
		notFound := jsonHandler(http.StatusNotFound, `{"message":"not found"}`)
		srv := newGatewayServer(t, notFound, notFound)
		defer srv.Close()
		err := probeAIGateway(t.Context(), newProbeClient(t, srv.URL))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not enabled on this workspace")
	})

	t.Run("transient failure (5xx both) is retryable, not disabled", func(t *testing.T) {
		unavailable := jsonHandler(http.StatusServiceUnavailable, `{"message":"try later"}`)
		srv := newGatewayServer(t, unavailable, unavailable)
		defer srv.Close()
		err := probeAIGateway(t.Context(), newProbeClient(t, srv.URL))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "transient error")
		assert.NotContains(t, err.Error(), "not enabled")
	})
}

func TestProbeModelServicesPageError(t *testing.T) {
	// A failure while paging surfaces as a probe error: the iterator can't tell a
	// first-page failure from a later-page one, so any page error is not treated
	// as a reachable "empty".
	srv := newGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_token") == "" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"next_page_token":"cursor-1"}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}, nil)
	defer srv.Close()

	apiClient, err := newProbeAPIClient(newProbeClient(t, srv.URL).Config)
	require.NoError(t, err)
	probe := probeModelServices(t.Context(), apiClient)
	assert.False(t, probe.reachable)
	assert.False(t, probe.resourceAvailable)
	assert.Error(t, probe.err)
}

func TestBuildAgentShimEvent(t *testing.T) {
	for _, agent := range agentlauncher.SupportedAgents {
		t.Run(agent.Name+" has an appropriate enum for telemetry", func(t *testing.T) {
			got := buildAgentShimEvent(agent.Name, agentShimOutcome{}, 0)
			assert.NotEqual(t, protos.SshAgentShimAgentUnspecified, got.Agent)
		})
	}

	t.Run("maps an unknown agent to unspecified", func(t *testing.T) {
		got := buildAgentShimEvent("wibble", agentShimOutcome{}, 0)
		assert.Equal(t, protos.SshAgentShimAgentUnspecified, got.Agent)
	})

	t.Run("successful launch reports success and no category", func(t *testing.T) {
		got := buildAgentShimEvent("claude", agentShimOutcome{}, 1500*time.Millisecond)
		assert.Equal(t, &protos.SshAgentShimEvent{
			Agent:           protos.SshAgentShimAgentClaudeCode,
			IsSuccess:       true,
			ErrorCategory:   protos.SshAgentShimErrorCategoryUnspecified,
			SetupDurationMs: 1500,
		}, got)
	})

	t.Run("failed launch reports the attributed category", func(t *testing.T) {
		got := buildAgentShimEvent("codex", agentShimOutcome{
			err: categorize(protos.SshAgentShimErrorCategoryGatewayAuthFailed, errors.New("boom")),
		}, 200*time.Millisecond)
		assert.Equal(t, &protos.SshAgentShimEvent{
			Agent:           protos.SshAgentShimAgentCodex,
			IsSuccess:       false,
			ErrorCategory:   protos.SshAgentShimErrorCategoryGatewayAuthFailed,
			SetupDurationMs: 200,
		}, got)
	})
}

func TestAgentShimOutcomeCategory(t *testing.T) {
	errFailed := errors.New("failed")

	tests := []struct {
		name    string
		outcome agentShimOutcome
		want    protos.SshAgentShimErrorCategory
	}{
		{
			name:    "success reports no category",
			outcome: agentShimOutcome{},
			want:    protos.SshAgentShimErrorCategoryUnspecified,
		},
		{
			name:    "attributed failure keeps its category",
			outcome: agentShimOutcome{err: categorize(protos.SshAgentShimErrorCategoryUvInstallFailed, errFailed)},
			want:    protos.SshAgentShimErrorCategoryUvInstallFailed,
		},
		{
			// A deeper attributed category survives a stage's coarse fallback.
			name:    "wrapped specific category survives the stage fallback",
			outcome: agentShimOutcome{err: ensureCategory(protos.SshAgentShimErrorCategoryToolchainSetupFailed, categorize(protos.SshAgentShimErrorCategoryNodeInstallFailed, errFailed))},
			want:    protos.SshAgentShimErrorCategoryNodeInstallFailed,
		},
		{
			name:    "unattributed failure reports unknown",
			outcome: agentShimOutcome{err: errFailed},
			want:    protos.SshAgentShimErrorCategoryUnknown,
		},
		{
			// A cancelled context means the user gave up, and wins over the failure site's category.
			name:    "cancelled context reports user aborted",
			outcome: agentShimOutcome{err: categorize(protos.SshAgentShimErrorCategoryToolchainSetupFailed, errFailed), ctxErr: context.Canceled},
			want:    protos.SshAgentShimErrorCategoryUserAborted,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.outcome.category())
		})
	}
}

func TestBootstrapToolchain(t *testing.T) {
	// bootstrapToolchain runs the fake POSIX executables below, and agent-shim is
	// only intended for Linux, so skip on Windows.
	if runtime.GOOS == "windows" {
		return
	}

	t.Run("returns the path to the Unity Gateway CLI", func(t *testing.T) {
		home := t.TempDir()
		writeFakeExec(t, filepath.Join(home, uvToolBinDir), ugExecutable, ":")
		writeFakeExec(t, nodeArchiveSpec("amd64").binDir(home), npmExecutable, ":")
		t.Setenv("PATH", t.TempDir())

		ugPath, err := bootstrapToolchain(cmdio.MockDiscard(t.Context()), home)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(home, uvToolBinDir, ugExecutable), ugPath)
	})

	t.Run("reports UNITY_GATEWAY_CLI_NOT_FOUND when the install leaves no CLI on PATH", func(t *testing.T) {
		home := t.TempDir()
		// uv "succeeds" without installing anything, so the post-setup lookup fails.
		writeFakeExec(t, uvArchiveSpec("amd64").binDir(home), "uv", ":")
		writeFakeExec(t, nodeArchiveSpec("amd64").binDir(home), npmExecutable, ":")
		t.Setenv("PATH", t.TempDir())

		_, err := bootstrapToolchain(cmdio.MockDiscard(t.Context()), home)
		require.Error(t, err)
		assert.Equal(t, protos.SshAgentShimErrorCategoryUnityGatewayCLINotFound, agentShimOutcome{err: err}.category())
	})
}

func TestSetEnvForUnityGateway(t *testing.T) {
	t.Run("passes the session token as DATABRICKS_BEARER", func(t *testing.T) {
		t.Setenv("DATABRICKS_TOKEN", "session-token")
		t.Setenv("DATABRICKS_BEARER", "stale-bearer")
		t.Setenv("UG_SKIP_OS_SETTINGS", "")
		t.Setenv("AI_GATEWAY_REQUEST_TAGS", "")

		require.NoError(t, setEnvForUnityGateway(t.Context()))
		assert.Equal(t, "session-token", os.Getenv("DATABRICKS_BEARER"))
		assert.Equal(t, "1", os.Getenv("UG_SKIP_OS_SETTINGS"))
		assert.JSONEq(t, `{"source":"databricks-ssh"}`, os.Getenv("AI_GATEWAY_REQUEST_TAGS"))
	})

	t.Run("leaves DATABRICKS_BEARER unset without a session token", func(t *testing.T) {
		t.Setenv("DATABRICKS_TOKEN", "")
		t.Setenv("DATABRICKS_BEARER", "")
		require.NoError(t, os.Unsetenv("DATABRICKS_BEARER"))
		t.Setenv("UG_SKIP_OS_SETTINGS", "")
		t.Setenv("AI_GATEWAY_REQUEST_TAGS", "")

		require.NoError(t, setEnvForUnityGateway(t.Context()))
		_, ok := os.LookupEnv("DATABRICKS_BEARER")
		assert.False(t, ok)
		assert.Equal(t, "1", os.Getenv("UG_SKIP_OS_SETTINGS"))
		assert.JSONEq(t, `{"source":"databricks-ssh"}`, os.Getenv("AI_GATEWAY_REQUEST_TAGS"))
	})
}

// fakeUgRecorder is the body of a stand-in `ug` that records its args to
// $FAKE_UG_LOG. It uses only shell builtins so it needs nothing on PATH.
const fakeUgRecorder = `echo "args: $*" > "$FAKE_UG_LOG"`

func TestRunAgentConfiguration(t *testing.T) {
	// runAgentConfiguration runs the fake POSIX `ug` below, and agent-shim is only
	// intended for Linux, so skip on Windows.
	if runtime.GOOS == "windows" {
		return
	}
	agent, ok := agentlauncher.AgentByName("claude")
	require.True(t, ok)

	t.Run("configures the agent for the workspace", func(t *testing.T) {
		binDir := t.TempDir()
		writeFakeExec(t, binDir, ugExecutable, fakeUgRecorder)
		marker := filepath.Join(t.TempDir(), "ug.log")
		t.Setenv("FAKE_UG_LOG", marker)
		t.Setenv("PATH", binDir)

		require.NoError(t, runAgentConfiguration(cmdio.MockDiscard(t.Context()), agent, "https://example.test"))

		out, err := os.ReadFile(marker)
		require.NoError(t, err)
		assert.Equal(t, "args: configure --agent claude --workspace https://example.test --enable-databricks-ai-tools\n", string(out))
	})

	t.Run("a failing configure reports AGENT_CONFIGURATION_FAILED", func(t *testing.T) {
		binDir := t.TempDir()
		writeFakeExec(t, binDir, ugExecutable, "exit 1")
		t.Setenv("PATH", binDir)

		err := runAgentConfiguration(cmdio.MockDiscard(t.Context()), agent, "https://example.test")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to configure claude")
		assert.Equal(t, protos.SshAgentShimErrorCategoryAgentConfigurationFailed, agentShimOutcome{err: err}.category())
	})
}

func TestPrepareAgentLaunch(t *testing.T) {
	agent, ok := agentlauncher.AgentByName("claude")
	require.True(t, ok)

	t.Run("passes the context args after the user's args", func(t *testing.T) {
		home := t.TempDir()
		argv, environ, err := prepareAgentLaunch(dbr.MockRuntime(t.Context(), serverlessRuntime), home, agent, []string{"--resume"})
		require.NoError(t, err)
		require.NotEmpty(t, argv)
		assert.Equal(t, []string{"claude", "--", "--resume", "--append-system-prompt-file", filepath.Join(home, agentRootDir, contextFile)}, argv[1:])
		assert.Equal(t, os.Environ(), environ)
	})

	t.Run("passes the context args before a '--' arg", func(t *testing.T) {
		home := t.TempDir()
		argv, environ, err := prepareAgentLaunch(dbr.MockRuntime(t.Context(), serverlessRuntime), home, agent, []string{"--max-budget-usd", "1", "--", "hello there"})
		require.NoError(t, err)
		require.NotEmpty(t, argv)
		assert.Equal(t, []string{"claude", "--", "--max-budget-usd", "1", "--append-system-prompt-file", filepath.Join(home, agentRootDir, contextFile), "--", "hello there"}, argv[1:])
		assert.Equal(t, os.Environ(), environ)
	})

	t.Run("a context setup failure reports AGENT_CONTEXT_SETUP_FAILED", func(t *testing.T) {
		// A regular file where the home directory should be makes creating the
		// context directory fail.
		home := filepath.Join(t.TempDir(), "home")
		require.NoError(t, os.WriteFile(home, nil, 0o644))

		_, _, err := prepareAgentLaunch(dbr.MockRuntime(t.Context(), serverlessRuntime), home, agent, nil)
		require.Error(t, err)
		assert.Equal(t, protos.SshAgentShimErrorCategoryAgentContextSetupFailed, agentShimOutcome{err: err}.category())
	})
}

func TestProbeAPIClientSendsAFailingReadOnce(t *testing.T) {
	// The probe is one-shot even when the CLI's config retries reads answered with 500.
	t.Setenv(retry.IntervalMsVariable, "1")
	requests := 0
	srv := newGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}, nil)
	defer srv.Close()

	cfg := newProbeClient(t, srv.URL).Config
	httptransport.RetryReads(cfg)
	apiClient, err := newProbeAPIClient(cfg)
	require.NoError(t, err)
	probe := probeModelServices(t.Context(), apiClient)
	assert.Error(t, probe.err)
	assert.Equal(t, 1, requests)
}
