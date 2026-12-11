package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/workspace"
	"github.com/databricks/cli/libs/ssh/releases"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"golang.org/x/net/http2"
)

type releaseProvider func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error)

// githubReleaseProvider is the provider UploadTunnelReleases tries first. Tests replace it
// to block GitHub.
var githubReleaseProvider releaseProvider = getGithubRelease

// githubDownloadTimeout bounds a GitHub download, body included: a proxy that answers and
// then stalls must count as a GitHub failure, so the PyPI fallback still runs.
const githubDownloadTimeout = 10 * time.Minute

// UploadTunnelReleases uploads the server binaries for version to the workspace. onUpload is
// called once an upload is actually going to start, not when a binary is already there.
func UploadTunnelReleases(ctx context.Context, client *databricks.WorkspaceClient, version, releasesDir string, onUpload func()) error {
	versionedDir, err := workspace.GetWorkspaceVersionedDir(ctx, client, version)
	if err != nil {
		return fmt.Errorf("failed to get versioned directory: %w", err)
	}

	// Upload the CLI bundle over HTTP/1.1. It is one large POST per architecture, so HTTP/2
	// buys us nothing, and some corporate proxies reset large HTTP/2 request bodies
	// with RST_STREAM(NO_ERROR), which aborts the upload. Forcing HTTP/1.1 only for
	// this client keeps the rest of the connect flow on HTTP/2.
	uploadClient, err := newHTTP11WorkspaceClient(client.Config)
	if err != nil {
		return fmt.Errorf("failed to create upload client: %w", err)
	}
	workspaceFiler, err := filer.NewWorkspaceFilesClient(uploadClient, versionedDir)
	if err != nil {
		return fmt.Errorf("failed to create workspace files client: %w", err)
	}

	getRelease := withPyPIFallback(githubReleaseProvider, getPyPIRelease)
	if releasesDir != "" {
		getRelease = getLocalRelease
	}
	return uploadReleases(ctx, workspaceFiler, getRelease, version, releasesDir, onUpload)
}

// withPyPIFallback returns a provider that downloads the release from GitHub and, when that
// fails, from the CLI's wheel on PyPI: networks that block GitHub often allow PyPI or point pip
// at a mirror of it. Once GitHub fails, the provider goes straight to PyPI for the remaining
// architectures. Development versions are not published to PyPI, so their GitHub error is
// returned as it is, as is the error of a canceled command.
func withPyPIFallback(github, pypi releaseProvider) releaseProvider {
	var githubErr error
	return func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		if githubErr == nil {
			release, err := github(ctx, architecture, version, releasesDir)
			if err == nil || build.IsDevelopmentVersion(version) || ctx.Err() != nil {
				return release, err
			}
			githubErr = err
			// Expected on networks that block GitHub, so not a warning. If PyPI fails too, the
			// error below carries the GitHub failure.
			log.Infof(ctx, "Failed to download the CLI release from GitHub, trying PyPI: %v", githubErr)
		}
		release, pypiErr := pypi(ctx, architecture, version, releasesDir)
		if pypiErr != nil {
			return nil, fmt.Errorf("%w\n\nDownloading it from the Python package index failed too: %w\n\n"+
				"The SSH tunnel uploads the Linux build of the Databricks CLI to your workspace. %s",
				githubErr, pypiErr, fallbackHint(ctx))
		}
		return release, nil
	}
}

// fallbackHint tells what to allow when neither GitHub nor the package index serves the
// release. A mirror is suggested only when none is configured.
func fallbackHint(ctx context.Context) string {
	const github = "Allow access to GitHub (github.com, release-assets.githubusercontent.com)"
	if pypiIndexURL(ctx) != defaultPyPIIndexURL {
		return github + ", or check that the HTTPS package index set by PIP_INDEX_URL, or index-url in " +
			"your per-user pip config, serves the databricks package"
	}
	return github + " or PyPI (pypi.org, files.pythonhosted.org), or set PIP_INDEX_URL, or index-url in " +
		"your per-user pip config, to an HTTPS PyPI mirror that serves the databricks package"
}

// newHTTP11WorkspaceClient returns a workspace client that is identical to one
// built from src but negotiates HTTP/1.1 only, by setting an HTTP/1.1 transport
// on its config. config.Config embeds a sync.Mutex and cannot be copied by value,
// so we reconstruct a fresh config from src's public attributes rather than clone
// the struct; the client then re-resolves auth from those attributes.
func newHTTP11WorkspaceClient(src *config.Config) (*databricks.WorkspaceClient, error) {
	cfg := &config.Config{}
	for _, attr := range config.ConfigAttributes {
		if attr.IsZero(src) {
			continue
		}
		if err := attr.SetS(cfg, attr.GetString(src)); err != nil {
			return nil, fmt.Errorf("failed to copy config attribute %s: %w", attr.Name, err)
		}
	}
	cfg.HTTPTransport = newHTTP11Transport(src)
	return databricks.NewWorkspaceClient((*databricks.Config)(cfg))
}

// newHTTP11Transport builds a fresh HTTP/1.1-only transport, mirroring the SDK's
// default transport tuning (see httpclient.makeDefaultTransport) but with HTTP/2
// left off. It must construct a fresh transport rather than clone one and disable
// HTTP/2 afterwards: cloning an HTTP/2-capable transport and then clearing
// ForceAttemptHTTP2 / TLSNextProto leaves the clone in an inconsistent state that
// fails every request with a bare EOF. A transport built HTTP/1.1-only from the
// start negotiates http/1.1 cleanly. See https://pkg.go.dev/net/http#Transport
func newHTTP11Transport(src *config.Config) *http.Transport {
	t := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       180 * time.Second,
		TLSHandshakeTimeout:   30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		// ForceAttemptHTTP2 is intentionally left false, and a non-nil, empty
		// TLSNextProto disables the transport's automatic HTTP/2 support.
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
	if src.InsecureSkipVerify {
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	// The upload runs under RetryWhileOffline, which needs the proxy's CONNECT status to tell an
	// outage from a refusal.
	reportProxyConnectStatus(t)
	return t
}

// binaryHashFileName is written beside each development build's databricks binary. It holds the
// sha256 of the archive the binary was unpacked from, so a later launch can tell whether the
// workspace already has these bytes.
const binaryHashFileName = "databricks.sha256"

func uploadReleases(ctx context.Context, workspaceFiler filer.Filer, getRelease releaseProvider, version, releasesDir string, onUpload func()) error {
	architectures := []string{"amd64", "arm64"}

	for _, arch := range architectures {
		if build.IsDevelopmentVersion(version) {
			if err := uploadDevelopmentArchive(ctx, workspaceFiler, getRelease, arch, version, releasesDir, onUpload); err != nil {
				return err
			}
			continue
		}

		fileName := getReleaseName(arch, version)
		remoteBinaryPath := filepath.ToSlash(filepath.Join(strings.TrimSuffix(fileName, ".zip"), "databricks"))
		_, err := workspaceFiler.Stat(ctx, remoteBinaryPath)
		if err == nil {
			log.Infof(ctx, "File %s already exists in the workspace, skipping upload", remoteBinaryPath)
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("failed to check if file %s exists in workspace: %w", remoteBinaryPath, err)
		}

		onUpload()
		releaseReader, err := getRelease(ctx, arch, version, releasesDir)
		if err != nil {
			return fmt.Errorf("failed to get archive for architecture %s: %w", arch, err)
		}
		defer releaseReader.Close()
		if err := writeArchive(ctx, workspaceFiler, fileName, releaseReader); err != nil {
			return err
		}
	}

	return nil
}

// uploadDevelopmentArchive uploads a development build's archive for arch unless the workspace
// already holds the same bytes. Every development build of an architecture goes to the same
// folder, so the folder name can't tell builds apart. The sha256 of the archive can: the binary
// is skipped when the hash recorded beside it matches and the binary is still there.
//
// The archive is read twice: once to hash it, and once more for the upload, which hashes the bytes
// it sends so the recorded value describes what was actually uploaded. Neither read keeps a copy of
// the archive here. The recorded hash is deleted before the upload and written only after it
// succeeds, so a failed upload leaves no hash that matches.
//
// Known limit, development builds only: every development build of an architecture shares one
// binary slot. Two overlapping launches of different development builds can interleave, so the
// last binary import and the last hash write may come from different launches, and a later launch
// of either can then skip with a binary that isn't its own. This is accepted for now because only
// developers run development builds; released CLIs avoid it with a folder per version. The hash is
// read before the binary is stat'ed, so the two checks aren't atomic either, which is the same
// overlap.
func uploadDevelopmentArchive(ctx context.Context, workspaceFiler filer.Filer, getRelease releaseProvider, arch, version, releasesDir string, onUpload func()) error {
	fileName := getReleaseName(arch, version)
	remoteFolder := strings.TrimSuffix(fileName, ".zip")
	remoteBinaryPath := filepath.ToSlash(filepath.Join(remoteFolder, "databricks"))
	remoteHashPath := filepath.ToSlash(filepath.Join(remoteFolder, binaryHashFileName))

	hash, err := hashArchive(ctx, getRelease, arch, version, releasesDir)
	if err != nil {
		return err
	}
	if recorded := readRecordedHash(ctx, workspaceFiler, remoteHashPath); recorded == hash {
		if _, err := workspaceFiler.Stat(ctx, remoteBinaryPath); err == nil {
			log.Infof(ctx, "Server binaries for %s already uploaded; skipping %s", version, remoteFolder)
			return nil
		}
	}

	onUpload()
	if err := deleteRecordedHash(ctx, workspaceFiler, remoteHashPath); err != nil {
		return err
	}
	uploadedHash, err := uploadArchive(ctx, workspaceFiler, getRelease, arch, version, releasesDir, fileName)
	if err != nil {
		return err
	}
	if err := workspaceFiler.Write(ctx, remoteHashPath, strings.NewReader(uploadedHash+"\n"), filer.OverwriteIfExists); err != nil {
		// Without the hash the next launch uploads the binary again, which is what happened before.
		log.Warnf(ctx, "Failed to record the uploaded binary's hash in %s: %v", remoteHashPath, err)
	}
	return nil
}

// hashArchive returns the hex sha256 of the release archive for arch. It streams the archive, so
// this function holds no copy of it; a download is already buffered once inside the provider.
func hashArchive(ctx context.Context, getRelease releaseProvider, arch, version, releasesDir string) (string, error) {
	archive, err := getRelease(ctx, arch, version, releasesDir)
	if err != nil {
		return "", fmt.Errorf("failed to get archive for architecture %s: %w", arch, err)
	}
	defer archive.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, archive); err != nil {
		return "", fmt.Errorf("failed to read archive for architecture %s: %w", arch, err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// uploadArchive gets the release archive for arch again and uploads it, returning the hex sha256
// of the bytes it sent.
func uploadArchive(ctx context.Context, workspaceFiler filer.Filer, getRelease releaseProvider, arch, version, releasesDir, fileName string) (string, error) {
	archive, err := getRelease(ctx, arch, version, releasesDir)
	if err != nil {
		return "", fmt.Errorf("failed to get archive for architecture %s: %w", arch, err)
	}
	defer archive.Close()
	sum := sha256.New()
	if err := writeArchive(ctx, workspaceFiler, fileName, io.TeeReader(archive, sum)); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// writeArchive uploads one release archive into its own folder. The import unpacks it, which
// leaves the databricks binary in that folder.
func writeArchive(ctx context.Context, workspaceFiler filer.Filer, fileName string, archive io.Reader) error {
	remoteSubFolder := strings.TrimSuffix(fileName, ".zip")
	remoteArchivePath := filepath.ToSlash(filepath.Join(remoteSubFolder, "databricks.zip"))
	remoteBinaryPath := filepath.ToSlash(filepath.Join(remoteSubFolder, "databricks"))

	err := workspaceFiler.Mkdir(ctx, remoteSubFolder)
	if err != nil {
		return fmt.Errorf("failed to create directory %s in workspace: %w", remoteSubFolder, err)
	}

	log.Infof(ctx, "Uploading %s to the workspace", fileName)
	// workspace-files/import-file API will automatically unzip the payload,
	// producing the filerRoot/remoteSubFolder/*archive-contents* structure, with 'databricks' binary inside.
	err = workspaceFiler.Write(ctx, remoteArchivePath, archive, filer.OverwriteIfExists, filer.CreateParentDirectories)
	if err != nil {
		if isProxyUploadError(err) {
			return fmt.Errorf("failed to upload file %s to workspace: %w\n\n"+
				"The upload was rejected before it finished. The CLI already sends this upload over HTTP/1.1, "+
				"so this is most likely a network intermediary (corporate egress proxy, VPN, or firewall/WAF) "+
				"enforcing a request-body size limit on POSTs to *.cloud.databricks.com. "+
				"Ask your network administrator to allow large uploads to that path, "+
				"or run this command from a network without such restrictions",
				remoteArchivePath, err)
		}
		return fmt.Errorf("failed to upload file %s to workspace: %w", remoteArchivePath, err)
	}
	log.Infof(ctx, "Successfully uploaded %s to workspace", remoteBinaryPath)
	return nil
}

// readRecordedHash returns the hash stored at path, or "" when it is missing or unreadable.
func readRecordedHash(ctx context.Context, workspaceFiler filer.Filer, path string) string {
	r, err := workspaceFiler.Read(ctx, path)
	if err != nil {
		log.Debugf(ctx, "No recorded binary hash at %s: %v", path, err)
		return ""
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, 256))
	if err != nil {
		log.Debugf(ctx, "Failed to read the recorded binary hash at %s: %v", path, err)
		return ""
	}
	return strings.TrimSpace(string(b))
}

// deleteRecordedHash removes the hash at path, if there is one.
func deleteRecordedHash(ctx context.Context, workspaceFiler filer.Filer, path string) error {
	err := workspaceFiler.Delete(ctx, path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to clear %s before the upload: %w", path, err)
	}
	return nil
}

// isProxyUploadError reports whether err looks like the binary upload was rejected
// or severed by a network intermediary (corporate proxy / VPN / firewall / WAF)
// rather than by Databricks — typically an enforced request-body size limit. Because
// the upload runs over HTTP/1.1 (see newHTTP11Transport), the usual signatures are a
// 413 response or a connection reset mid-body. The HTTP/2 stream-reset checks are
// kept as a guard in case the upload ever runs over HTTP/2 again; that error reaches
// us either as a typed http2.StreamError or, when a transport layer re-formats it,
// as a string that still preserves the "stream error ... stream ID" shape.
func isProxyUploadError(err error) bool {
	if aerr, ok := errors.AsType[*apierr.APIError](err); ok {
		return aerr.StatusCode == http.StatusRequestEntityTooLarge
	}
	if errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	if _, ok := errors.AsType[http2.StreamError](err); ok {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "stream error") && strings.Contains(msg, "stream ID")
}

func getReleaseName(architecture, version string) string { return releases.Name(architecture, version) }

func getLocalRelease(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
	return releases.OpenLocal(ctx, architecture, version, releasesDir)
}

// getGithubRelease downloads the release archive from GitHub into memory, so that a body
// that is cut off or stalls fails here rather than during the upload.
func getGithubRelease(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, githubDownloadTimeout)
	defer cancel()
	body, err := releases.OpenPublished(ctx, architecture, version, releasesDir)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	archive, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("failed to download %s from GitHub: %w", getReleaseName(architecture, version), err)
	}
	return io.NopCloser(bytes.NewReader(archive)), nil
}

// UploadTunnelReleasesWithProgress uploads the binaries as UploadTunnelReleases does, retrying
// while the network is unreachable until deadline (a zero deadline means one attempt). The spinner
// runs only while an upload is actually going on, so a skipped upload prints just its log line.
func UploadTunnelReleasesWithProgress(ctx context.Context, client *databricks.WorkspaceClient, version, releasesDir string, deadline time.Time) error {
	startUpload, stopSpinner := uploadProgress(ctx)
	err := RetryWhileOffline(ctx, deadline, func(ctx context.Context) error {
		return UploadTunnelReleases(ctx, client, version, releasesDir, startUpload)
	})
	stopSpinner()
	if err != nil {
		return fmt.Errorf("failed to upload ssh-tunnel binaries: %w", err)
	}
	return nil
}

// uploadProgress returns the onUpload callback for UploadTunnelReleases and a stop function. The
// first call to onUpload prints "Uploading binaries..." and starts a spinner; later calls do
// nothing. A run where nothing is uploaded prints nothing, and stop is then a no-op.
func uploadProgress(ctx context.Context) (startUpload, stop func()) {
	var stopSpinner func()
	startUpload = func() {
		if stopSpinner != nil {
			return
		}
		cmdio.LogString(ctx, "Uploading binaries...")
		sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
		sp.Update("Uploading binaries...")
		stopSpinner = sp.Close
	}
	stop = func() {
		if stopSpinner != nil {
			stopSpinner()
		}
	}
	return startUpload, stop
}
