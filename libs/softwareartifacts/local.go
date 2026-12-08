package softwareartifacts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/moby/moby/client"
)

const exportFilePattern = "databricks-software-artifacts-import-*.tar"

// dockerClient is the part of the Moby client that the import uses.
type dockerClient interface {
	ImageInspect(ctx context.Context, imageID string, opts ...client.ImageInspectOption) (client.ImageInspectResult, error)
	ImageSave(ctx context.Context, imageIDs []string, opts ...client.ImageSaveOption) (client.ImageSaveResult, error)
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
	// image is nil when the store does not have the source or cannot be reached.
	image v1.Image
	// tempFile holds the export of the image. The caller removes it, also after an error.
	tempFile string
	// unreachable says why the store could not be checked.
	unreachable error
}

// lookUpLocal exports the source from the local Docker image store, if the store has it. A nil store, as with
// --pull, is never checked.
func lookUpLocal(ctx context.Context, store *localStore, source string) (localImage, error) {
	if store == nil {
		return localImage{}, nil
	}
	if store.client == nil {
		return localImage{unreachable: store.missingContext}, nil
	}
	_, err := store.client.ImageInspect(ctx, source)
	switch {
	case cerrdefs.IsNotFound(err):
		return localImage{}, nil
	case client.IsErrConnectionFailed(err):
		return localImage{unreachable: fmt.Errorf("the Docker daemon at %s is not reachable: %w", store.endpoint, err)}, nil
	case err != nil:
		return localImage{}, fmt.Errorf("inspect %s in the local Docker image store: %w", source, err)
	}
	cmdio.LogString(ctx, "Reading "+source+" from the local Docker image store")
	tempFile, err := exportImage(ctx, store.client, source)
	if err != nil {
		return localImage{tempFile: tempFile}, err
	}
	img, err := tarball.ImageFromPath(tempFile, nil)
	if err != nil {
		return localImage{tempFile: tempFile}, fmt.Errorf("read the export of %s: %w", source, err)
	}
	return localImage{image: img, tempFile: tempFile}, nil
}

// exportImage streams the export of a local image to a temp file, so that a large image does not go through memory.
// It returns the path of the file, also when the export fails.
func exportImage(ctx context.Context, c dockerClient, source string) (string, error) {
	file, err := os.CreateTemp("", exportFilePattern)
	if err != nil {
		return "", fmt.Errorf("create a temp file for the export of %s: %w", source, err)
	}
	saved, err := c.ImageSave(ctx, []string{source})
	if err == nil {
		_, err = io.Copy(file, saved)
		err = errors.Join(err, saved.Close())
	}
	if err != nil && ctx.Err() != nil {
		// A canceled export fails with a read on a closed body, which does not say why it stopped.
		err = context.Cause(ctx)
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return file.Name(), fmt.Errorf("export %s from the local Docker image store: %w", source, err)
	}
	return file.Name(), nil
}

func removeTempFile(ctx context.Context, path string) {
	if err := os.Remove(path); err != nil {
		log.Warnf(ctx, "could not remove the temp file %s: %v", filepath.ToSlash(path), err)
	}
}
