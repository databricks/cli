package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLegacyNumberTextsCollectedAtLoad(t *testing.T) {
	root, diags := LoadFromBytes("databricks.yml", []byte(`
bundle:
  name: 2024.10
variables:
  id:
    default: 0012345678901234
  count:
    default: 7
  quoted:
    default: "2.10"
`))
	require.NoError(t, diags.Error())

	byPath := map[string][]string{}
	for _, text := range root.LegacyNumberTexts() {
		byPath[text.Path.String()] = append([]string{text.Text}, text.Legacy...)
	}
	assert.Equal(t, map[string][]string{
		"bundle.name": {"2024.10", "2024.1"},
		// A string field formats it with strconv, an interpolation with fmt.Sprint.
		"variables.id.default": {"0012345678901234", "12345678901234", "1.2345678901234e+13"},
	}, byPath)
}

func TestLegacyNumberTextsMerged(t *testing.T) {
	root, diags := LoadFromBytes("databricks.yml", []byte("bundle:\n  name: 2024.10\n"))
	require.NoError(t, diags.Error())
	other, diags := LoadFromBytes("other.yml", []byte("variables:\n  v:\n    default: 1.50\n"))
	require.NoError(t, diags.Error())

	require.NoError(t, root.Merge(other))
	assert.Len(t, root.LegacyNumberTexts(), 2)
}

func TestLegacyCandidates(t *testing.T) {
	texts := []LegacyNumberText{
		{Text: "2024.10", Legacy: []string{"2024.1"}},
		{Text: "2.10", Legacy: []string{"2.1"}},
		{Text: "007", Legacy: []string{"7"}},
	}

	assert.Nil(t, LegacyCandidates("/Workspace/x/state", texts))
	assert.Equal(t, []string{"dev_u_7"}, LegacyCandidates("dev_u_007", texts))
	// The longer text is replaced first, so 2024.10 does not turn into 2024.1 through "2.10".
	assert.Equal(t, []string{"/b/2024.1/v2.10", "/b/2024.10/v2.1", "/b/2024.1/v2.1"},
		LegacyCandidates("/b/2024.10/v2.10", texts))
}
