package serving_endpoints

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every example's --json body must be valid JSON, so users can copy it as is.
func TestPtHelpExamplesAreValidJSON(t *testing.T) {
	body := regexp.MustCompile(`(?s)--json '(.*?)'`)
	for name, text := range map[string]string{
		"create-provisioned-throughput-endpoint":        createPtEndpointExamples,
		"update-provisioned-throughput-endpoint-config": updatePtEndpointConfigExamples,
	} {
		t.Run(name, func(t *testing.T) {
			matches := body.FindAllStringSubmatch(text, -1)
			require.NotEmpty(t, matches)
			for _, m := range matches {
				assert.True(t, json.Valid([]byte(m[1])), "invalid JSON: %s", m[1])
			}
		})
	}
}

func TestPtCommandHelpIncludesExamples(t *testing.T) {
	// The generated constructors apply the overrides in this package, so calling
	// them directly shows the help the user sees.
	for name, cmd := range map[string]*cobra.Command{
		"create-provisioned-throughput-endpoint":        newCreateProvisionedThroughputEndpoint(),
		"update-provisioned-throughput-endpoint-config": newUpdateProvisionedThroughputEndpointConfig(),
	} {
		t.Run(name, func(t *testing.T) {
			assert.Contains(t, cmd.Long, "Example", name)
		})
	}
}
