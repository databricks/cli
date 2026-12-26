package client

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/workspace"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
)

func TestIsProxyUploadError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "413 request entity too large",
			err:  &apierr.APIError{StatusCode: http.StatusRequestEntityTooLarge, Message: "request too large"},
			want: true,
		},
		{
			name: "connection reset mid-body",
			err:  fmt.Errorf(`Post "https://example/...": write tcp: %w`, syscall.ECONNRESET),
			want: true,
		},
		{
			name: "typed http2.StreamError wrapped",
			err:  fmt.Errorf(`Post "https://example/api/2.0/workspace-files/import-file/...": %w`, http2.StreamError{StreamID: 15, Code: http2.ErrCodeNo}),
			want: true,
		},
		{
			name: "stringified stream error",
			err:  errors.New("stream error: stream ID 15; NO_ERROR; received from peer"),
			want: true,
		},
		{
			name: "non-413 API error",
			err:  &apierr.APIError{StatusCode: http.StatusForbidden, Message: "permission denied"},
			want: false,
		},
		{
			name: "unrelated error",
			err:  errors.New("connection refused"),
			want: false,
		},
		{
			name: "API error message",
			err:  errors.New("RESOURCE_DOES_NOT_EXIST: path does not exist"),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isProxyUploadError(tt.err))
		})
	}
}

func TestNewHTTP11TransportDisablesHTTP2(t *testing.T) {
	tr := newHTTP11Transport(&config.Config{})
	assert.False(t, tr.ForceAttemptHTTP2)
	assert.NotNil(t, tr.TLSNextProto)
	assert.Empty(t, tr.TLSNextProto)
}

func TestNewHTTP11WorkspaceClient(t *testing.T) {
	src := &config.Config{
		Host:               "https://test.databricks.test",
		Token:              "dapi-test",
		InsecureSkipVerify: true,
	}

	w, err := newHTTP11WorkspaceClient(src)
	require.NoError(t, err)

	// Auth-relevant attributes are carried over to the reconstructed config.
	assert.Equal(t, src.Host, w.Config.Host)
	assert.Equal(t, src.Token, w.Config.Token)
	assert.True(t, w.Config.InsecureSkipVerify)

	// The reconstructed client forces HTTP/1.1 via its transport.
	tr, ok := w.Config.HTTPTransport.(*http.Transport)
	require.True(t, ok)
	assert.False(t, tr.ForceAttemptHTTP2)
	assert.Empty(t, tr.TLSNextProto)

	// The source config is not mutated: it keeps its own (nil) transport.
	assert.Nil(t, src.HTTPTransport)
}

func TestUploadReleasesWithExistingBinary(t *testing.T) {
	tests := []struct {
		name         string
		version      string
		wantUploaded []string
	}{
		{
			name:         "release version skips the upload",
			version:      "1.12.0",
			wantUploaded: nil,
		},
		{
			name:         "dev version without a recorded hash uploads the binary",
			version:      "1.12.1-dev+abcdef123456",
			wantUploaded: []string{"amd64", "arm64"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			workspaceFiler, err := filer.NewLocalClient(t.TempDir())
			require.NoError(t, err)
			for _, arch := range []string{"amd64", "arm64"} {
				remoteBinaryPath := strings.TrimSuffix(getReleaseName(arch, tt.version), ".zip") + "/databricks"
				err := workspaceFiler.Write(ctx, remoteBinaryPath, strings.NewReader("old"), filer.CreateParentDirectories)
				require.NoError(t, err)
			}

			// A development archive is read twice, once to hash it and once to upload it, so the
			// uploads are counted from the archive writes rather than the provider calls.
			recorder := &recordingFiler{Filer: workspaceFiler}
			getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("new")), nil
			}

			err = uploadReleases(ctx, recorder, getRelease, tt.version, "", func() {})
			require.NoError(t, err)
			var uploaded []string
			for _, arch := range []string{"amd64", "arm64"} {
				for _, name := range recorder.archiveWrites {
					if strings.Contains(name, "_linux_"+arch+"/") {
						uploaded = append(uploaded, arch)
					}
				}
			}
			assert.Equal(t, tt.wantUploaded, uploaded)
		})
	}
}

// releaseArchive returns a zip holding the databricks binary. The import-file
// endpoint unzips uploaded archives, so it has to be valid.
func releaseArchive(t *testing.T) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	_, err := zw.Create("databricks")
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestUploadReleasesSendsEachArchiveOnce(t *testing.T) {
	tests := []struct {
		name    string
		version string
		uploads int
		want    []string
	}{
		{
			name:    "release version into new folders",
			version: "1.12.0",
			uploads: 1,
			want: []string{
				"databricks_cli_1.12.0_linux_amd64 200",
				"databricks_cli_1.12.0_linux_arm64 200",
			},
		},
		{
			name:    "dev version again into existing folders skips the same archive",
			version: "1.12.1-dev+abcdef123456",
			uploads: 2,
			want: []string{
				"databricks_cli_linux_amd64 200",
				"databricks_cli_linux_arm64 200",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			var mu sync.Mutex
			var imports []string
			server.ResponseCallback = func(req *testserver.Request, resp *testserver.EncodedResponse) {
				// Only the archives: the hash file beside each binary is imported too.
				if !strings.HasPrefix(req.URL.Path, "/api/2.0/workspace-files/import-file/") || !strings.HasSuffix(req.URL.Path, ".zip") {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				imports = append(imports, fmt.Sprintf("%s %d", path.Base(path.Dir(req.URL.Path)), resp.StatusCode))
			}
			client, err := databricks.NewWorkspaceClient(&databricks.Config{
				Host:  server.URL,
				Token: "testtoken",
			})
			require.NoError(t, err)
			workspaceFiler, err := filer.NewWorkspaceFilesClient(client, "/Workspace/Users/tester@databricks.test/.databricks/ssh-tunnel/"+tt.version)
			require.NoError(t, err)

			archive := releaseArchive(t)
			getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(archive)), nil
			}
			for range tt.uploads {
				err = uploadReleases(t.Context(), workspaceFiler, getRelease, tt.version, "", func() {})
				require.NoError(t, err)
			}

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, tt.want, imports)
		})
	}
}

// githubArchive returns a release archive, as GitHub serves it, with the binary and a
// file that is not checked.
func githubArchive(t *testing.T, binary string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{"databricks": binary, "LICENSE": "license"} {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// setLinuxBinaryDigests makes the client carry the digests of the binaries, keyed by
// architecture, until the test ends.
func setLinuxBinaryDigests(t *testing.T, binaries map[string]string) {
	previous := linuxBinarySHA256
	t.Cleanup(func() { linuxBinarySHA256 = previous })
	linuxBinarySHA256 = func(arch string) string {
		binary, ok := binaries[arch]
		if !ok {
			return ""
		}
		return sha256Hex(binary)
	}
}

func sha256Hex(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func TestWithDigestCheck(t *testing.T) {
	served := githubArchive(t, "the binary that was served")
	provider := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(served)), nil
	}

	tests := []struct {
		name string
		// carried is the binary whose digest the client carries for amd64; empty means none.
		carried string
		wantErr string
	}{
		{
			name:    "the binary of the release",
			carried: "the binary that was served",
		},
		{
			name:    "another binary",
			carried: "the binary of the release",
			wantErr: "the databricks binary in the downloaded databricks_cli_1.27.0_linux_amd64.zip has SHA-256 digest " +
				sha256Hex("the binary that was served") + ", but the binary of this CLI release has " + sha256Hex("the binary of the release"),
		},
		{
			name: "a build that carries no digest takes the archive as it is",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binaries := map[string]string{}
			if tt.carried != "" {
				binaries["amd64"] = tt.carried
			}
			setLinuxBinaryDigests(t, binaries)
			release, err := withDigestCheck(provider)(t.Context(), "amd64", testWheelVersion, "")
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			got, err := io.ReadAll(release)
			require.NoError(t, err)
			assert.Equal(t, served, got)
		})
	}
}

func TestWithDigestCheckErrors(t *testing.T) {
	setLinuxBinaryDigests(t, map[string]string{"amd64": "the binary"})

	failing := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return nil, errors.New("failed to download: HTTP 403")
	}
	_, err := withDigestCheck(failing)(t.Context(), "amd64", testWheelVersion, "")
	require.EqualError(t, err, "failed to download: HTTP 403")

	var empty bytes.Buffer
	require.NoError(t, zip.NewWriter(&empty).Close())
	for name, archive := range map[string][]byte{
		"failed to check databricks_cli_1.27.0_linux_amd64.zip: the archive has no databricks binary": empty.Bytes(),
		"failed to check databricks_cli_1.27.0_linux_amd64.zip: zip: not a valid zip file":            []byte("not an archive"),
	} {
		provider := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(archive)), nil
		}
		_, err := withDigestCheck(provider)(t.Context(), "amd64", testWheelVersion, "")
		require.EqualError(t, err, name)
	}
}

// With digests in the client, a binary that is not the release's is refused whichever
// source serves it, and nothing is uploaded.
func TestUploadTunnelReleasesRefusesAnotherBinary(t *testing.T) {
	served := testBinaries()
	index := newTestIndex(t, testIndexFiles(t, served), testIndexOptions{})
	ctx := sshIndexContext(t, index.URL+"/simple")
	setLinuxBinaryDigests(t, map[string]string{"amd64": "the amd64 binary of the release", "arm64": "the arm64 binary of the release"})

	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	github := githubReleaseProvider
	t.Cleanup(func() { githubReleaseProvider = github })
	githubReleaseProvider = func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(githubArchive(t, "not the release's binary, from GitHub"))), nil
	}

	err = UploadTunnelReleases(ctx, client, testWheelVersion, "", func() {})
	require.ErrorContains(t, err, "the databricks binary in the downloaded databricks_cli_1.27.0_linux_amd64.zip has SHA-256 digest")
	require.ErrorContains(t, err, "Downloading it from the Python package index failed too: the databricks binary in the downloaded")
	step, class := binaryUploadFailure(err)
	assert.Equal(t, protos.SshTunnelBinaryUploadStepDownload, step)
	assert.Equal(t, protos.SshTunnelBinaryUploadErrorDigestMismatch, class)

	versionedDir, err := workspace.GetWorkspaceVersionedDir(ctx, client, testWheelVersion)
	require.NoError(t, err)
	workspaceFiler, err := filer.NewWorkspaceFilesClient(client, versionedDir)
	require.NoError(t, err)
	_, err = workspaceFiler.Stat(ctx, path.Join(strings.TrimSuffix(getReleaseName("amd64", testWheelVersion), ".zip"), "databricks"))
	require.ErrorIs(t, err, fs.ErrNotExist)
}

// A GitHub archive that fails the check counts as a GitHub failure: the index is tried,
// and its binary is taken because it is the release's.
func TestUploadTunnelReleasesTakesTheReleaseBinaryFromAnySource(t *testing.T) {
	binaries := testBinaries()
	index := newTestIndex(t, testIndexFiles(t, binaries), testIndexOptions{})
	ctx := sshIndexContext(t, index.URL+"/simple")
	setLinuxBinaryDigests(t, map[string]string{"amd64": string(binaries["amd64"]), "arm64": string(binaries["arm64"])})

	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	github := githubReleaseProvider
	t.Cleanup(func() { githubReleaseProvider = github })
	githubReleaseProvider = func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(githubArchive(t, "not the release's binary, from GitHub"))), nil
	}
	require.NoError(t, UploadTunnelReleases(ctx, client, testWheelVersion, "", func() {}))

	versionedDir, err := workspace.GetWorkspaceVersionedDir(ctx, client, testWheelVersion)
	require.NoError(t, err)
	workspaceFiler, err := filer.NewWorkspaceFilesClient(client, versionedDir)
	require.NoError(t, err)
	for arch, binary := range binaries {
		r, err := workspaceFiler.Read(ctx, path.Join(strings.TrimSuffix(getReleaseName(arch, testWheelVersion), ".zip"), "databricks"))
		require.NoError(t, err)
		got, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		assert.Equal(t, binary, got, arch)
	}
}

func TestWithPyPIFallback(t *testing.T) {
	errGithub := errors.New("dial tcp: lookup github.com: no such host")
	errPyPI := errors.New("failed to fetch the databricks package from pypi.org: HTTP 403")

	provider := func(name string, err error, calls *[]string) releaseProvider {
		return func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
			*calls = append(*calls, name)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(strings.NewReader(name)), nil
		}
	}

	tests := []struct {
		name      string
		version   string
		githubErr error
		pypiErr   error
		// canceled cancels the command before the download.
		canceled  bool
		wantCalls []string
		want      string
		wantErrs  []error
	}{
		{
			name:      "GitHub works",
			version:   testWheelVersion,
			wantCalls: []string{"github"},
			want:      "github",
		},
		{
			name:      "GitHub fails",
			version:   testWheelVersion,
			githubErr: errGithub,
			wantCalls: []string{"github", "pypi"},
			want:      "pypi",
		},
		{
			name:      "both fail",
			version:   testWheelVersion,
			githubErr: errGithub,
			pypiErr:   errPyPI,
			wantCalls: []string{"github", "pypi"},
			wantErrs:  []error{errGithub, errPyPI},
		},
		{
			name:      "command canceled",
			version:   testWheelVersion,
			githubErr: context.Canceled,
			canceled:  true,
			wantCalls: []string{"github"},
			wantErrs:  []error{context.Canceled},
		},
		{
			name:      "development versions are not on PyPI",
			version:   "1.27.1-dev+abcdef123456",
			githubErr: errGithub,
			wantCalls: []string{"github"},
			wantErrs:  []error{errGithub},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			getRelease := withPyPIFallback(provider("github", tt.githubErr, &calls), provider("pypi", tt.pypiErr, &calls))
			ctx, cancel := context.WithCancel(sshIndexContext(t, ""))
			defer cancel()
			if tt.canceled {
				cancel()
			}

			release, err := getRelease(ctx, "amd64", tt.version, "")
			assert.Equal(t, tt.wantCalls, calls)
			if tt.wantErrs != nil {
				for _, wantErr := range tt.wantErrs {
					assert.ErrorIs(t, err, wantErr)
				}
				return
			}
			require.NoError(t, err)
			got, err := io.ReadAll(release)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestWithPyPIFallbackSkipsGitHubOnceItFails(t *testing.T) {
	var calls []string
	github := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		calls = append(calls, "github "+architecture)
		return nil, errors.New("dial tcp: i/o timeout")
	}
	pypi := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		calls = append(calls, "pypi "+architecture)
		return io.NopCloser(strings.NewReader(architecture)), nil
	}
	getRelease := withPyPIFallback(github, pypi)
	for _, arch := range []string{"amd64", "arm64"} {
		release, err := getRelease(t.Context(), arch, testWheelVersion, "")
		require.NoError(t, err)
		require.NoError(t, release.Close())
	}
	assert.Equal(t, []string{"github amd64", "pypi amd64", "pypi arm64"}, calls)
}

// The fallback is announced once, at the default log level, with the host of the index and
// without the GitHub error, which can quote the signed URL of a redirect.
func TestWithPyPIFallbackWarnsWhichIndexIsUsed(t *testing.T) {
	github := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return nil, errors.New("failed to download https://release-assets.test/cli.zip?sig=signed-token: HTTP 403")
	}
	pypi := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(architecture)), nil
	}

	var logs bytes.Buffer
	ctx := sshIndexContext(t, "https://user:secret@pypi-mirror.test/simple")
	ctx = log.NewContext(ctx, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	getRelease := withPyPIFallback(github, pypi)
	for _, arch := range []string{"amd64", "arm64"} {
		release, err := getRelease(ctx, arch, testWheelVersion, "")
		require.NoError(t, err)
		require.NoError(t, release.Close())
	}

	assert.Equal(t, 1, strings.Count(logs.String(), "Trying the Python package index at pypi-mirror.test for the SSH server binary"), logs.String())
	assert.NotContains(t, logs.String(), "signed-token")
	assert.NotContains(t, logs.String(), "secret")
}

func TestWithPyPIFallbackNamesWhatToAllow(t *testing.T) {
	failing := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return nil, errors.New("blocked")
	}

	tests := []struct {
		name     string
		indexURL string
		wantErr  string
	}{
		{
			name: "no index configured",
			wantErr: "Downloading it from the Python package index failed too: blocked\n\n" +
				"The SSH tunnel uploads the Linux build of the Databricks CLI to your workspace. " +
				"Allow access to GitHub (github.com, release-assets.githubusercontent.com) or PyPI " +
				"(pypi.org, files.pythonhosted.org), or set DATABRICKS_SSH_PYPI_INDEX_URL " +
				"to an HTTPS PyPI mirror that you trust to serve the databricks package",
		},
		{
			name:     "mirror configured",
			indexURL: "https://pypi-mirror.test/simple",
			wantErr: "Allow access to GitHub (github.com, release-assets.githubusercontent.com), or check that the " +
				"HTTPS package index set by DATABRICKS_SSH_PYPI_INDEX_URL serves the databricks package",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := sshIndexContext(t, tt.indexURL)
			_, err := withPyPIFallback(failing, failing)(ctx, "amd64", testWheelVersion, "")
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// TestUploadReleasesFromPyPI uploads, with GitHub blocked, the archives built from the wheels
// to the fake workspace, which unpacks them as the import-file endpoint does, and reads back
// the binaries the bootstrap runs.
func TestUploadReleasesFromPyPI(t *testing.T) {
	binaries := testBinaries()
	index := newTestIndex(t, testIndexFiles(t, binaries), testIndexOptions{})
	ctx := sshIndexContext(t, index.URL+"/simple")

	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	github := githubReleaseProvider
	t.Cleanup(func() { githubReleaseProvider = github })
	githubReleaseProvider = func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return nil, errors.New("failed to download: HTTP 403")
	}
	require.NoError(t, UploadTunnelReleases(ctx, client, testWheelVersion, "", func() {}))

	versionedDir, err := workspace.GetWorkspaceVersionedDir(ctx, client, testWheelVersion)
	require.NoError(t, err)
	workspaceFiler, err := filer.NewWorkspaceFilesClient(client, versionedDir)
	require.NoError(t, err)
	for arch, binary := range binaries {
		remoteBinaryPath := path.Join(strings.TrimSuffix(getReleaseName(arch, testWheelVersion), ".zip"), "databricks")
		r, err := workspaceFiler.Read(ctx, remoteBinaryPath)
		require.NoError(t, err)
		got, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		assert.Equal(t, binary, got, arch)
	}
}

func TestBinaryUploadFailureClassifiesError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want protos.SshTunnelBinaryUploadError
	}{
		{
			name: "child node limit comes as a 403 but is not a permission error",
			err:  &apierr.APIError{StatusCode: http.StatusForbidden, ErrorCode: maxChildNodeSizeExceeded},
			want: protos.SshTunnelBinaryUploadErrorChildNodeLimit,
		},
		{
			name: "403 from the API",
			err:  &apierr.APIError{StatusCode: http.StatusForbidden, ErrorCode: "PERMISSION_DENIED"},
			want: protos.SshTunnelBinaryUploadErrorPermissionDenied,
		},
		{
			name: "401 from the API",
			err:  &apierr.APIError{StatusCode: http.StatusUnauthorized},
			want: protos.SshTunnelBinaryUploadErrorPermissionDenied,
		},
		{
			name: "access denied to a path",
			err:  fmt.Errorf("access denied: %w", fs.ErrPermission),
			want: protos.SshTunnelBinaryUploadErrorPermissionDenied,
		},
		{
			name: "413 from the API",
			err:  &apierr.APIError{StatusCode: http.StatusRequestEntityTooLarge},
			want: protos.SshTunnelBinaryUploadErrorRequestTooLarge,
		},
		{
			name: "5xx from the API",
			err:  &apierr.APIError{StatusCode: http.StatusServiceUnavailable},
			want: protos.SshTunnelBinaryUploadErrorServerError,
		},
		{
			name: "another status from the API",
			err:  &apierr.APIError{StatusCode: http.StatusBadRequest},
			want: protos.SshTunnelBinaryUploadErrorHTTPError,
		},
		{
			name: "unknown certificate authority",
			err:  x509.UnknownAuthorityError{},
			want: protos.SshTunnelBinaryUploadErrorTLS,
		},
		{
			name: "proxy that cannot reach the host",
			err:  &ProxyConnectError{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway"},
			want: protos.SshTunnelBinaryUploadErrorNetwork,
		},
		{
			name: "proxy that refuses the CONNECT",
			err:  &ProxyConnectError{StatusCode: http.StatusProxyAuthRequired, Status: "407 Proxy Authentication Required"},
			want: protos.SshTunnelBinaryUploadErrorProxyRefused,
		},
		{
			name: "DNS failure",
			err:  &net.DNSError{Err: "no such host", Name: "example.test", IsNotFound: true},
			want: protos.SshTunnelBinaryUploadErrorNetwork,
		},
		{
			name: "connection reset",
			err:  fmt.Errorf("write tcp: %w", syscall.ECONNRESET),
			want: protos.SshTunnelBinaryUploadErrorConnectionReset,
		},
		{
			name: "HTTP/2 stream reset",
			err:  http2.StreamError{StreamID: 15, Code: http2.ErrCodeNo},
			want: protos.SshTunnelBinaryUploadErrorConnectionReset,
		},
		{
			name: "deadline passed",
			err:  context.DeadlineExceeded,
			want: protos.SshTunnelBinaryUploadErrorTimeout,
		},
		{
			name: "untyped error",
			err:  errors.New("failed to download: HTTP 403"),
			want: protos.SshTunnelBinaryUploadErrorOther,
		},
		{
			name: "binary that is not the release's",
			err:  &digestMismatchError{release: "databricks_cli_1.27.0_linux_amd64.zip", got: "aa", want: "bb"},
			want: protos.SshTunnelBinaryUploadErrorDigestMismatch,
		},
		{
			name: "GitHub digest mismatch joined with a PyPI DNS failure",
			err: fmt.Errorf("%w\n\nDownloading it from the Python package index failed too: %w",
				&digestMismatchError{release: "databricks_cli_1.27.0_linux_amd64.zip", got: "aa", want: "bb"},
				&net.DNSError{Err: "no such host", Name: "pypi.org", IsNotFound: true}),
			want: protos.SshTunnelBinaryUploadErrorDigestMismatch,
		},
		{
			name: "GitHub DNS failure joined with an untyped PyPI error",
			err: fmt.Errorf("%w\n\nDownloading it from the Python package index failed too: %w",
				&net.DNSError{Err: "no such host", Name: "github.com", IsNotFound: true},
				errors.New("failed to download: HTTP 404")),
			want: protos.SshTunnelBinaryUploadErrorNetwork,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Wrapped as uploadReleases and then Run wrap it.
			err := &binaryUploadError{step: protos.SshTunnelBinaryUploadStepUpload, err: fmt.Errorf("ctx: %w", tt.err)}
			step, class := binaryUploadFailure(fmt.Errorf("failed to upload ssh-tunnel binaries: %w", err))
			assert.Equal(t, protos.SshTunnelBinaryUploadStepUpload, step)
			assert.Equal(t, tt.want, class)
		})
	}
}

func TestUploadReleasesReportsFailedStep(t *testing.T) {
	const version = "1.12.0"
	const versionedDir = "/Workspace/Users/tester@databricks.test/.databricks/ssh-tunnel/" + version

	archive := releaseArchive(t)
	getArchive := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive)), nil
	}

	tests := []struct {
		name string
		// handlers overrides the fake workspace: the first registration of a path wins.
		handlers   func(server *testserver.Server)
		getRelease releaseProvider
		wantStep   protos.SshTunnelBinaryUploadStep
		wantClass  protos.SshTunnelBinaryUploadError
		wantErr    string
	}{
		{
			name: "upload refused",
			handlers: func(server *testserver.Server) {
				server.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
					return testserver.Response{
						StatusCode: http.StatusForbidden,
						Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "no write permission"},
					}
				})
			},
			getRelease: getArchive,
			wantStep:   protos.SshTunnelBinaryUploadStepUpload,
			wantClass:  protos.SshTunnelBinaryUploadErrorPermissionDenied,
			wantErr:    "failed to upload file databricks_cli_1.12.0_linux_amd64/databricks.zip to workspace: access denied: " + versionedDir + "/databricks_cli_1.12.0_linux_amd64/databricks.zip",
		},
		{
			// Before any download, as the folder always was: a workspace that refuses it fails
			// without waiting on GitHub.
			name: "folder refused",
			handlers: func(server *testserver.Server) {
				server.Handle("POST", "/api/2.0/workspace/mkdirs", func(req testserver.Request) any {
					return testserver.Response{
						StatusCode: http.StatusInternalServerError,
						Body:       map[string]string{"error_code": "INTERNAL_ERROR", "message": "internal error"},
					}
				})
			},
			getRelease: func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
				t.Error("the archive is fetched before its folder exists")
				return nil, errors.New("unexpected")
			},
			wantStep:  protos.SshTunnelBinaryUploadStepMkdir,
			wantClass: protos.SshTunnelBinaryUploadErrorServerError,
			wantErr:   "failed to create directory databricks_cli_1.12.0_linux_amd64 in workspace: internal error",
		},
		{
			name: "download failed",
			getRelease: func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
				return nil, errors.New("failed to download: HTTP 404")
			},
			wantStep:  protos.SshTunnelBinaryUploadStepDownload,
			wantClass: protos.SshTunnelBinaryUploadErrorOther,
			wantErr:   "failed to get archive for architecture amd64: failed to download: HTTP 404",
		},
		{
			name: "existing binary could not be checked",
			handlers: func(server *testserver.Server) {
				server.Handle("GET", "/api/2.0/workspace/get-status", func(req testserver.Request) any {
					return testserver.Response{
						StatusCode: http.StatusInternalServerError,
						Body:       map[string]string{"error_code": "INTERNAL_ERROR", "message": "internal error"},
					}
				})
			},
			getRelease: getArchive,
			wantStep:   protos.SshTunnelBinaryUploadStepStat,
			wantClass:  protos.SshTunnelBinaryUploadErrorServerError,
			wantErr:    "failed to check if file databricks_cli_1.12.0_linux_amd64/databricks exists in workspace: internal error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			if tt.handlers != nil {
				tt.handlers(server)
			}
			testserver.AddDefaultHandlers(server)
			client, err := databricks.NewWorkspaceClient(&databricks.Config{
				Host:  server.URL,
				Token: "testtoken",
				// Fail at once instead of retrying the 5xx.
				RetryTimeoutSeconds: 1,
			})
			require.NoError(t, err)
			workspaceFiler, err := filer.NewWorkspaceFilesClient(client, versionedDir)
			require.NoError(t, err)

			err = uploadReleases(t.Context(), workspaceFiler, tt.getRelease, version, "", func() {})
			require.Error(t, err)
			assert.Equal(t, tt.wantErr, err.Error())
			step, class := binaryUploadFailure(err)
			assert.Equal(t, tt.wantStep, step)
			assert.Equal(t, tt.wantClass, class)
		})
	}
}
