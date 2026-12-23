package prompt

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The picker's labels are the workspace's names. TERM=dumb runs the picker in huh's accessible
// mode, which writes each option to stderr as a line.
func TestPickerLabelsEscapeControlCharacters(t *testing.T) {
	const label = "wh\x1b]0;pwned\x07\x1b[31m\nnext"
	const escaped = `wh\u001b]0;pwned\u0007\u001b[31m\nnext`
	items := []ListItem{{ID: "a", Label: label}}
	pickers := map[string]func(t *testing.T, ctx context.Context) error{
		"list": func(t *testing.T, ctx context.Context) error {
			_, err := PromptFromList(ctx, "Warehouse", "none", items, true)
			return err
		},
		"paged": func(t *testing.T, ctx context.Context) error {
			_, _, err := promptFromPagedFetcher(ctx, "Warehouse", "none", &PagedFetcher{Items: items}, true, nil)
			return err
		},
	}
	for name, pick := range pickers {
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			opts := cmdio.TestOptions{PromptSupported: true, Environ: map[string]string{"TERM": "dumb"}}
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader("1\n"), &bytes.Buffer{}, &stderr, opts))
			require.NoError(t, pick(t, ctx))
			assert.NotContains(t, stderr.String(), "\x1b]0;")
			assert.NotContains(t, stderr.String(), "\x1b[31m")
			assert.Contains(t, stderr.String(), escaped)
		})
	}
}

func TestAppPickerLabelEscapesControlCharacters(t *testing.T) {
	label := appPickerLabel(apps.App{Name: "app\x1b[31m", Description: "d\x1b]0;pwned\x07\nx"})
	assert.Equal(t, `app\u001b[31m — d\u001b]0;pwned\u0007\nx`, label)
}
