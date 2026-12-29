package process

import (
	"context"
	"os"
	"os/signal"
)

// NotifyInterrupt catches sigs: it returns a context that is canceled when the
// process receives one of them, and a function that stops catching them and
// returns the signal received, or nil.
func NotifyInterrupt(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
	ctx, cancel := context.WithCancel(ctx)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sigs...)
	var got os.Signal
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case got = <-ch:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, func() os.Signal {
		signal.Stop(ch)
		cancel()
		<-done
		if got != nil {
			return got
		}
		// One that arrived after ctx ended.
		select {
		case sig := <-ch:
			return sig
		default:
			return nil
		}
	}
}
