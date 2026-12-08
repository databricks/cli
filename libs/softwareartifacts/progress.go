package softwareartifacts

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	v1 "github.com/google/go-containerregistry/pkg/v1"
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
	// updates gets the push progress from remote.WithProgress, which closes it when the push returns.
	updates chan v1.Update
	done    chan struct{}
	stopped chan struct{}
}

// startProgress starts the progress lines of an import. The caller must call stop when the import returns.
func startProgress(ctx context.Context, interval time.Duration) *importProgress {
	p := &importProgress{
		// remote.WithProgress blocks the push on each send, so the buffer covers the time to write a line.
		updates: make(chan v1.Update, 64),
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
	updates := p.updates
	var pushed v1.Update
	for {
		select {
		case <-p.done:
			return
		case update, ok := <-updates:
			switch {
			case !ok:
				// A nil channel never receives, so the loop stops reading the closed channel.
				updates = nil
			case update.Error == nil:
				pushed = update
			}
		case <-ticker.C:
			cmdio.LogString(ctx, progressLine(progressPhase(p.phase.Load()), p.exported.Load(), pushed))
		}
	}
}

// progressLine describes the progress of an import, for example "Pushed 1.2/4.8 GB".
func progressLine(phase progressPhase, exported int64, pushed v1.Update) string {
	switch phase {
	case phaseExport:
		return "Exported " + formatBytes(exported, 0)
	case phasePush:
		return "Pushed " + formatBytes(pushed.Complete, pushed.Total)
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

// byteCounter adds the length of each write to n.
type byteCounter struct {
	n *atomic.Int64
}

func (c byteCounter) Write(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return len(b), nil
}
