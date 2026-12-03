// Package sdkgoparity measures how far the requests and the output of sdk-go are from the
// classic SDK's for every CLI method, and keeps the measured differences from changing
// unnoticed. It holds only tests, so the CLI binary links none of it.
package sdkgoparity

import (
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "write known_differences.json and REPORT.md from this run")

// measure runs the harness over every cli_v1 method.
func measure(t *testing.T) (*harness, []*pair) {
	var v1 cliV1Spec
	require.NoError(t, readSpec(cliV1SpecPath, &v1))
	var mod climodSpec
	require.NoError(t, readSpec(climodSpecPath, &mod))
	server := newRecorder(t)
	h := &harness{
		server:   server,
		clients:  newClients(t, server),
		mod:      &mod,
		synth:    &synthesizer{mod: &mod},
		compared: map[string]int{},
	}
	pairs := pairMethods(&v1, &mod)
	for _, p := range pairs {
		h.run(t.Context(), p)
	}
	sortFindings(h.findings)
	return h, pairs
}

// TestParity fails on a difference that known_differences.json doesn't hold, on an entry
// that the run no longer measures, and when REPORT.md is not the report of this run.
func TestParity(t *testing.T) {
	h, pairs := measure(t)
	for _, f := range h.findings {
		if f.category == nil {
			t.Errorf("no category explains %s (%s, %s, %s): %s", f.name, f.method, f.caseName, f.diff.part, f.diff.detail)
		}
	}
	if t.Failed() {
		return
	}
	measured := knownDifferences(h.findings)
	report := renderReport(h, pairs)

	file, err := readKnownDifferences(knownDifferencesPath)
	require.NoError(t, err)
	if *update {
		b, err := file.updated(measured).render()
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(knownDifferencesPath, b, 0o644))
		require.NoError(t, os.WriteFile(reportPath, []byte(report), 0o644))
		return
	}

	unlisted, stale := compareKnown(file.methods, measured)
	for _, d := range unlisted {
		t.Errorf("%s does not hold this difference of %s (%s, %s): %s", knownDifferencesPath, d.Method, d.Case, d.Part, d.Difference)
	}
	for _, d := range stale {
		t.Errorf("%s holds a difference that the run no longer measures, of %s (%s, %s): %s", knownDifferencesPath, d.Method, d.Case, d.Part, d.Difference)
	}
	committed, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	// A checkout with core.autocrlf writes the report with CRLF line endings.
	assert.Equal(t, strings.ReplaceAll(string(committed), "\r\n", "\n"), report, "%s is out of date", reportPath)
	if t.Failed() {
		t.Log("Run go test ./internal/sdkgoparity -update to write the files from this run.")
	}
}
