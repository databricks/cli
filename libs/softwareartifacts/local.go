package softwareartifacts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/moby/moby/client"
	"golang.org/x/net/http/httpproxy"
)

const exportFilePattern = "databricks-software-artifacts-import-*.tar"

// probeTimeout bounds the second dial to the daemon. A refused connection fails at once, but a dial to a busy named
// pipe retries until its context ends.
const probeTimeout = 2 * time.Second

// dockerClient is the part of the Moby client that the import uses.
type dockerClient interface {
	ImageInspect(ctx context.Context, imageID string, opts ...client.ImageInspectOption) (client.ImageInspectResult, error)
	ImageSave(ctx context.Context, imageIDs []string, opts ...client.ImageSaveOption) (client.ImageSaveResult, error)
	Dialer() func(context.Context) (net.Conn, error)
	Close() error
}

// localStore is the local Docker image store, which the import checks before the registry.
type localStore struct {
	client   dockerClient
	endpoint dockerEndpoint
	// missingContext is set, and client is nil, when the current Docker context does not exist.
	missingContext error
}

func openLocalStore(ctx context.Context) (*localStore, error) {
	endpoint, err := resolveDockerEndpoint(ctx)
	if _, ok := errors.AsType[contextNotFoundError](err); ok {
		return &localStore{missingContext: err}, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := client.New(client.WithHost(endpoint.host))
	if err != nil {
		return nil, fmt.Errorf("create a client for the Docker daemon at %s: %w", endpoint, err)
	}
	return &localStore{client: c, endpoint: endpoint}, nil
}

func (s *localStore) close(ctx context.Context) {
	if s.client == nil {
		return
	}
	if err := s.client.Close(); err != nil {
		log.Debugf(ctx, "close the Docker client: %v", err)
	}
}

type localImage struct {
	// image is nil when the store does not have the source or no daemon runs.
	image v1.Image
	// tempFile holds the export of the image. The caller removes it, also after an error.
	tempFile string
	// notFound is set when the store does not have the source.
	notFound bool
	// unreachable says why the store could not be checked.
	unreachable error
}

// lookUpLocal exports src from the local Docker image store, if the store has it. A nil store, as with --pull, is
// never checked.
func lookUpLocal(ctx context.Context, store *localStore, src name.Reference, progress *importProgress) (localImage, error) {
	if store == nil {
		return localImage{}, nil
	}
	if store.client == nil {
		return localImage{unreachable: store.missingContext}, nil
	}
	_, err := store.client.ImageInspect(ctx, src.Name())
	switch {
	case cerrdefs.IsNotFound(err):
		return localImage{notFound: true}, nil
	case client.IsErrConnectionFailed(err):
		if cause := noDaemonCause(ctx, store, err); cause != nil {
			return localImage{unreachable: fmt.Errorf("no Docker daemon runs at %s: %w", store.endpoint, cause)}, nil
		}
		return localImage{}, fmt.Errorf("connect to the Docker daemon at %s: %w. Fix access to Docker, or pass --pull to read the image from its registry", store.endpoint, err)
	case err != nil:
		return localImage{}, fmt.Errorf("inspect %s in the local Docker image store: %w", src, err)
	}
	cmdio.LogString(ctx, fmt.Sprintf("Exporting %s from the local Docker image store", src))
	progress.enter(phaseExport)
	tempFile, err := exportImage(ctx, store.client, src, &progress.exported)
	if err != nil {
		return localImage{tempFile: tempFile}, err
	}
	img, err := readExport(tempFile, src)
	if err != nil {
		return localImage{tempFile: tempFile}, err
	}
	config, err := img.ConfigFile()
	if err != nil {
		return localImage{tempFile: tempFile}, fmt.Errorf("read the config of the export of %s: %w", src, err)
	}
	platform := v1.Platform{OS: config.OS, Architecture: config.Architecture, Variant: config.Variant}
	cmdio.LogString(ctx, fmt.Sprintf("Reading %s from the local Docker image store (%s)", src, platform))
	return localImage{image: img, tempFile: tempFile}, nil
}

// noDaemonCause returns why no daemon runs at the endpoint of store, or nil when a daemon can run there but cannot be
// used. connErr is the connection failure of the Moby client.
func noDaemonCause(ctx context.Context, store *localStore, connErr error) error {
	// The Moby client keeps the cause of a missing socket or named pipe.
	if errors.Is(connErr, os.ErrNotExist) {
		return connErr
	}
	// A direct dial does not show why a request through a proxy failed.
	if usesProxy(ctx, store.endpoint.host) {
		return nil
	}
	// The Moby client drops the cause of a refused connection, so dial again to read it.
	if err := dialDaemon(ctx, store.client); errors.Is(err, connectionRefused) {
		return err
	}
	return nil
}

// usesProxy reports whether the Moby client sends its requests to the daemon at host through an HTTP proxy. Its
// transport uses http.ProxyFromEnvironment for a tcp:// endpoint, and this reads the same settings through libs/env.
func usesProxy(ctx context.Context, host string) bool {
	daemonURL, err := url.Parse(host)
	if err != nil || daemonURL.Scheme != "tcp" {
		return false
	}
	daemonURL.Scheme = "http"
	config := httpproxy.Config{
		HTTPProxy:  firstEnv(ctx, "http_proxy", "HTTP_PROXY"),
		HTTPSProxy: firstEnv(ctx, "https_proxy", "HTTPS_PROXY"),
		NoProxy:    firstEnv(ctx, "no_proxy", "NO_PROXY"),
		CGI:        env.Get(ctx, "REQUEST_METHOD") != "",
	}
	proxy, err := config.ProxyFunc()(daemonURL)
	// An invalid proxy setting also fails the request of the transport.
	return err != nil || proxy != nil
}

// firstEnv returns the value of the first of keys that is set, in the order of httpproxy.FromEnvironment.
func firstEnv(ctx context.Context, keys ...string) string {
	for _, key := range keys {
		if value := env.Get(ctx, key); value != "" {
			return value
		}
	}
	return ""
}

// dialDaemon connects to the daemon of c and closes the connection. It returns the error of the connection.
func dialDaemon(ctx context.Context, c dockerClient) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	conn, err := c.Dialer()(ctx)
	if err != nil {
		return err
	}
	return conn.Close()
}

// exportImage streams the export of a local image to a temp file, so that a large image does not go through memory.
// It returns the path of the file, also when the export fails.
func exportImage(ctx context.Context, c dockerClient, src name.Reference, exported *atomic.Int64) (string, error) {
	file, err := os.CreateTemp("", exportFilePattern)
	if err != nil {
		return "", fmt.Errorf("create a temp file for the export of %s: %w", src, err)
	}
	// Name gives an explicit tag. Without a tag, the export holds every tag of the repository.
	saved, err := c.ImageSave(ctx, []string{src.Name()})
	if err == nil {
		_, err = io.Copy(file, io.TeeReader(saved, byteCounter{n: exported}))
		err = errors.Join(err, saved.Close())
	}
	if err != nil && ctx.Err() != nil {
		// A canceled export fails with a read on a closed body, which does not say why it stopped.
		err = context.Cause(ctx)
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return file.Name(), fmt.Errorf("export %s from the local Docker image store: %w", src, err)
	}
	return file.Name(), nil
}

// readExport reads the one image in the export of src at path.
func readExport(path string, src name.Reference) (v1.Image, error) {
	manifest, err := tarball.LoadManifest(func() (io.ReadCloser, error) { return os.Open(path) })
	if err != nil {
		return nil, fmt.Errorf("read the export of %s: %w", src, err)
	}
	if len(manifest) > 1 {
		return nil, fmt.Errorf("the export of %s from the local Docker image store has %d images, and the import takes one. Pass --pull to read the image from its registry", src, len(manifest))
	}
	img, err := tarball.ImageFromPath(path, nil)
	if err != nil {
		return nil, fmt.Errorf("read the export of %s: %w", src, err)
	}
	return img, nil
}

func removeTempFile(ctx context.Context, path string) {
	if err := os.Remove(path); err != nil {
		log.Warnf(ctx, "could not remove the temp file %s: %v", filepath.ToSlash(path), err)
	}
}
