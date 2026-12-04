package bundle

import (
	"context"
	"fmt"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest/termtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runInitInTerminal(t *testing.T, args []string, flags map[string]string) *termtest.Term[struct{}] {
	cmd := newInitCommand()
	for name, value := range flags {
		require.NoError(t, cmd.Flags().Set(name, value))
	}
	return termtest.Run(t, func(ctx context.Context) (struct{}, error) {
		cmd.SetContext(ctx)
		return struct{}{}, cmd.RunE(cmd, args)
	})
}

func pickTemplate(tm *termtest.Term[struct{}], filter, item string) {
	tm.WaitFor("Template to use")
	tm.Type(filter)
	tm.WaitFor(item)
	tm.Type(termtest.KeyEnter)
}

// An empty argument (e.g. an unset variable in `bundle init "$TEMPLATE"`) gets
// the same prompt as no argument, including its handling of the choices that
// are not regular templates.
func TestInitEmptyTemplateArgPromptsLikeNoArg(t *testing.T) {
	for _, args := range [][]string{nil, {""}} {
		t.Run(fmt.Sprintf("args=%q", args), func(t *testing.T) {
			t.Run("custom", func(t *testing.T) {
				tm := runInitInTerminal(t, args, nil)
				pickTemplate(tm, "custom", "custom...")
				_, err := tm.Result()
				require.NoError(t, err)
				assert.Contains(t, tm.Raw(), "Please specify a path or Git repository to use a custom template.")
			})

			// The --template-dir check runs first in the AppKit init, so its
			// error shows the choice reached it without starting the init.
			t.Run("appkit", func(t *testing.T) {
				tm := runInitInTerminal(t, args, map[string]string{"template-dir": "subdir"})
				pickTemplate(tm, "appkit", "app-appkit")
				_, err := tm.Result()
				require.ErrorContains(t, err, "--template-dir is not supported for app-appkit")
			})

			t.Run("no terminal", func(t *testing.T) {
				cmd := newInitCommand()
				cmd.SetContext(cmdio.MockDiscard(t.Context()))
				err := cmd.RunE(cmd, args)
				assert.EqualError(t, err, "prompting is not supported. Please specify the path, name or URL of the template to use")
			})
		})
	}
}
