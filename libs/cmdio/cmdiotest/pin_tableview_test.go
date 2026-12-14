package cmdiotest_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/tableview"
	"github.com/databricks/cli/libs/termemu"
)

// TestTableviewPin_SearchInput pins what tableview's search input does with
// Alt+f and a bracketed paste, and the styled screen around it.
func TestTableviewPin_SearchInput(t *testing.T) {
	t.Parallel()
	rows := make([][]string, 0, 20)
	for i := 1; i <= 20; i++ {
		rows = append(rows, []string{fmt.Sprintf("item-%02d", i), "ready"})
	}
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		in, out := cmdiotest.Streams(ctx)
		return struct{}{}, tableview.RunWithOptions(ctx, out, []string{"NAME", "STATE"}, rows, tableview.RunOptions{
			Input:  in,
			Width:  cmdio.TestTerminalWidth,
			Height: cmdio.TestTerminalHeight,
		})
	})
	tm.WaitForScreen("item-01")
	goldenStyled(t, tm, "01-initial")
	tm.Type("/")
	// Settle only waits for output to go quiet, which can happen before the
	// "/" was read. The prompt on screen shows it was.
	tm.WaitForScreen("/ █")
	typeKeys(tm, "it", termemu.KeyAltF, paste("em-1"))
	tm.Golden("02-search-input")
	tm.Type(termemu.KeyEnter)
	goldenStyled(t, tm, "03-after-search")
	tm.Type("q")
	_, err := tm.Result()
	goldenText(t, "04-result", fmt.Sprintf("err: %v", err))
}
