package cmdio

import (
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLogConcurrentWrites(t *testing.T) {
	// Goroutines such as the deploy's parallel resource workers log at once, through both the
	// styled and the raw path, to a stderr that need not be safe for concurrent writes.
	ctx, stderr := NewTestContextWithStderr(t.Context())
	const n = 50
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if i%2 == 0 {
				LogString(ctx, "line")
			} else {
				LogRawString(ctx, "line")
			}
		})
	}
	wg.Wait()
	assert.Equal(t, strings.Repeat("line\n", n), stderr.String())
}
