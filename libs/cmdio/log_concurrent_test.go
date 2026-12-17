package cmdio

import (
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
)

func TestLogConcurrentWrites(t *testing.T) {
	// Goroutines such as the deploy's parallel resource workers log and print diagnostics at
	// once, through every plain path, to a stderr that need not be safe for concurrent writes.
	ctx, stderr := NewTestContextWithStderr(t.Context())
	const n = 50
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			switch i % 3 {
			case 0:
				LogString(ctx, "line")
			case 1:
				LogRawString(ctx, "line")
			default:
				assert.NoError(t, RenderDiagnostics(ctx, diag.Diagnostics{{Severity: diag.Warning, Summary: "warn"}}))
			}
		})
	}
	wg.Wait()
	out := stderr.String()
	assert.Equal(t, n-n/3, strings.Count(out, "line\n"))
	assert.Equal(t, n/3, strings.Count(out, "Warning: warn\n"))
}
