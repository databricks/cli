package aircmd

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func completionTestLines(lines ...string) []string {
	return append(append([]string{logCompletionRule, "Execution Summary", logCompletionRule}, lines...), logCompletionRule)
}

func TestLogCompletionSummary(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		success bool
	}{
		{
			name:    "success",
			lines:   completionTestLines("Environment setup: 1.2s", "User code: 2m 03s", "Time in container: 2m 04s", "Completed at Tue Dec  1 12:00:00 UTC 2026"),
			success: true,
		},
		{
			name:  "setup failure",
			lines: completionTestLines("Time in container: 0.1s", "ERROR: Script failed with exit code 7 after 0s"),
		},
		{
			name:  "user failure",
			lines: completionTestLines("Environment setup: 1.2s", "User code: 3.4s", "Time in container: 4.6s", "ERROR: Script failed with exit code 143 after 4s"),
		},
		{
			name:    "no setup timing",
			lines:   completionTestLines("User code: 1h 02m 03s", "Time in container: 1h 02m 03s", "Completed at Tue Dec 1 12:00:00 UTC 2026"),
			success: true,
		},
		{
			name:    "no user timing",
			lines:   completionTestLines("Environment setup: 1.2s", "Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026"),
			success: true,
		},
		{
			name:    "old timing format",
			lines:   completionTestLines("Total time: 32s", "User code execution time: 30s", "Completed at Tue Dec 1 12:00:00 UTC 2026"),
			success: true,
		},
		{
			name:  "old setup failure",
			lines: completionTestLines("Total time: 2s", "ERROR: Script failed with exit code 1 after 2s"),
		},
		{
			name:  "standalone result",
			lines: []string{"Completed at Tue Dec 1 12:00:00 UTC 2026"},
		},
		{
			name:  "three line suffix alone",
			lines: []string{"Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026", logCompletionRule},
		},
		{
			name:  "missing result",
			lines: completionTestLines("Time in container: 1.2s"),
		},
		{
			name:  "missing timing value",
			lines: completionTestLines("Time in container: ", "Completed at Tue Dec 1 12:00:00 UTC 2026"),
		},
		{
			name:  "missing completion value",
			lines: completionTestLines("Time in container: 1.2s", "Completed at "),
		},
		{
			name:  "interleaved output",
			lines: completionTestLines("Time in container: 1.2s", "other output", "Completed at Tue Dec 1 12:00:00 UTC 2026"),
		},
		{
			name:  "duplicate timing",
			lines: completionTestLines("Environment setup: 1.2s", "Environment setup: 1.2s", "Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026"),
		},
		{
			name:  "output after summary",
			lines: append(completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026"), "background output"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c logCompletion
			c.observe(strings.Join(tt.lines, "\n") + "\n")
			assert.Equal(t, tt.success, c.succeeded())
		})
	}
}

func TestLogCompletionRequiresClosingRule(t *testing.T) {
	var c logCompletion
	lines := completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026")
	for _, line := range lines[:len(lines)-1] {
		c.observe(line)
	}
	assert.False(t, c.succeeded())
	c.observe(logCompletionRule)
	assert.True(t, c.succeeded())
}
