package softwareartifacts

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// progressInterval is the time between two progress lines of an import.
const progressInterval = 30 * time.Second

// progressPhase is the part of an import that a progress line describes.
type progressPhase int32

const (
	phaseWait progressPhase = iota
	phaseExport
	phasePush
)

// importProgress writes a progress line to stderr at each interval, from the start of an import to its end, also
// while no bytes move.
type importProgress struct {
	phase    atomic.Int32
	exported atomic.Int64
	// pushed counts the bytes of the upload requests, and total estimates them. A total of zero means no estimate.
	pushed  atomic.Int64
	total   atomic.Int64
	done    chan struct{}
	stopped chan struct{}
}

// startProgress starts the progress lines of an import. The caller must call stop when the import returns.
func startProgress(ctx context.Context, interval time.Duration) *importProgress {
	p := &importProgress{
		done:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
	go p.run(ctx, interval)
	return p
}

func (p *importProgress) enter(phase progressPhase) {
	p.phase.Store(int32(phase))
}

// stop ends the progress lines. It returns after the last line.
func (p *importProgress) stop() {
	close(p.done)
	<-p.stopped
}

func (p *importProgress) run(ctx context.Context, interval time.Duration) {
	defer close(p.stopped)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-ticker.C:
			cmdio.LogString(ctx, progressLine(progressPhase(p.phase.Load()), p.exported.Load(), p.pushed.Load(), p.total.Load()))
		}
	}
}

// progressLine describes the progress of an import, for example "Pushed 1.2/4.8 GB".
func progressLine(phase progressPhase, exported, pushed, total int64) string {
	switch phase {
	case phaseExport:
		return "Exported " + formatBytes(exported, 0)
	case phasePush:
		// Before the first upload, go-containerregistry compresses each layer of a local image to learn its size.
		if pushed == 0 {
			return "Preparing the layers"
		}
		return "Pushed " + formatBytes(pushed, total)
	default:
		return "Waiting for the source"
	}
}

// formatBytes formats n, and total when it is not zero, in the decimal unit of the larger, for example "1.2/4.8 GB".
func formatBytes(n, total int64) string {
	unit, size := "kB", 1e3
	switch largest := max(n, total); {
	case largest >= 1e12:
		unit, size = "TB", 1e12
	case largest >= 1e9:
		unit, size = "GB", 1e9
	case largest >= 1e6:
		unit, size = "MB", 1e6
	}
	if total == 0 {
		return fmt.Sprintf("%.1f %s", float64(n)/size, unit)
	}
	return fmt.Sprintf("%.1f/%.1f %s", float64(n)/size, float64(total)/size, unit)
}

// pushSize estimates the bytes that a push of t uploads: each unique manifest, config and layer once. A blob that
// DAR has already, or a retried request, makes the bytes sent differ from the estimate.
func pushSize(t remote.Taggable) (int64, error) {
	sizes := map[v1.Hash]int64{}
	if err := addPushSizes(t, sizes); err != nil {
		return 0, err
	}
	var total int64
	for _, size := range sizes {
		total += size
	}
	return total, nil
}

// addPushSizes adds the size of t and of each manifest and blob that it refers to, by digest.
func addPushSizes(t remote.Taggable, sizes map[v1.Hash]int64) error {
	switch t := t.(type) {
	case *remote.Descriptor:
		sizes[t.Digest] = t.Size
		switch {
		case t.MediaType.IsIndex():
			idx, err := t.ImageIndex()
			if err != nil {
				return err
			}
			return addIndexSizes(idx, sizes)
		case t.MediaType.IsImage():
			img, err := t.Image()
			if err != nil {
				return err
			}
			return addBlobSizes(img, sizes)
		}
		return nil
	case v1.Image:
		// For a local image, this computes the manifest that the push uses, so no layer is compressed again.
		digest, err := t.Digest()
		if err != nil {
			return err
		}
		size, err := t.Size()
		if err != nil {
			return err
		}
		sizes[digest] = size
		return addBlobSizes(t, sizes)
	default:
		return fmt.Errorf("cannot estimate the size of a %T", t)
	}
}

func addIndexSizes(idx v1.ImageIndex, sizes map[v1.Hash]int64) error {
	manifest, err := idx.IndexManifest()
	if err != nil {
		return err
	}
	for _, child := range manifest.Manifests {
		sizes[child.Digest] = child.Size
		switch {
		case child.MediaType.IsIndex():
			nested, err := idx.ImageIndex(child.Digest)
			if err != nil {
				return err
			}
			if err := addIndexSizes(nested, sizes); err != nil {
				return err
			}
		case child.MediaType.IsImage():
			img, err := idx.Image(child.Digest)
			if err != nil {
				return err
			}
			if err := addBlobSizes(img, sizes); err != nil {
				return err
			}
		}
	}
	return nil
}

func addBlobSizes(img v1.Image, sizes map[v1.Hash]int64) error {
	manifest, err := img.Manifest()
	if err != nil {
		return err
	}
	sizes[manifest.Config.Digest] = manifest.Config.Size
	for _, layer := range manifest.Layers {
		// The push skips a foreign layer, as of a Windows base image.
		if layer.MediaType.IsDistributable() {
			sizes[layer.Digest] = layer.Size
		}
	}
	return nil
}

// byteCounter adds the length of each write to n.
type byteCounter struct {
	n *atomic.Int64
}

func (c byteCounter) Write(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return len(b), nil
}
