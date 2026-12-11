package cmdiotest_test

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/require"
)

// TestColorPin_Swatch pins, for each environment of the color matrix, the
// color helpers and a renderer-minted style, and whether the renderer reports
// color for the screen. The color capability comes from the environment, as in
// a real command.
//
// The screen stands for a terminal, so the renderer and the helpers follow
// cmdio's color decision: the rows that turn color off (no-color, term-dumb,
// term-unset, term-vt100, term-screen, ci, clicolor-0) are plain and the
// others are colored.
func TestColorPin_Swatch(t *testing.T) {
	t.Parallel()
	for _, ce := range colorEnvs() {
		t.Run(ce.name, func(t *testing.T) {
			t.Parallel()
			skipIfTERMIgnored(t, ce)
			// Only the swatch shows what TERM=dumb does to color; the other pins
			// render nothing colored for that row. termenv ignores TERM on Windows.
			if ce.name == "term-dumb" && runtime.GOOS == "windows" {
				t.Skip("termenv ignores TERM on Windows")
			}
			tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Env: ce.env, ColorFromEnv: true, MapNewline: true}, func(ctx context.Context) (struct{}, error) {
				_, screen := cmdiotest.Streams(ctx)
				r, color := cmdio.NewRenderer(ctx, screen)
				cmdio.LogString(ctx, fmt.Sprintf("renderer color: %t", color))
				cmdio.LogString(ctx, "helpers: "+cmdio.Red(ctx, "red")+" "+cmdio.Green(ctx, "green")+" "+cmdio.Blue(ctx, "blue")+" "+
					cmdio.HiBlack(ctx, "hiblack")+" "+cmdio.HiBlue(ctx, "hiblue")+" "+cmdio.Bold(ctx, "bold")+" "+cmdio.Faint(ctx, "faint"))
				cmdio.LogString(ctx, "renderer: "+r.NewStyle().Bold(true).Render("bold")+" "+r.NewStyle().Reverse(true).Render("reverse"))
				// Bypasses LogString, so the helpers' own color decision stays
				// visible even if LogString starts stripping SGR.
				fmt.Fprintln(screen, "direct: "+cmdio.Red(ctx, "red")+" "+cmdio.Bold(ctx, "bold"))
				return struct{}{}, nil
			})
			_, err := tm.Result()
			require.NoError(t, err)
			goldenStyled(t, tm, "01-swatch")
		})
	}
}

// TestColorPin_Select pins the styled screen of a select prompt for each
// environment of the color matrix.
func TestColorPin_Select(t *testing.T) {
	t.Parallel()
	for _, ce := range colorEnvs() {
		t.Run(ce.name, func(t *testing.T) {
			t.Parallel()
			skipIfTERMIgnored(t, ce)
			tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Env: ce.env, ColorFromEnv: true}, func(ctx context.Context) (string, error) {
				return cmdio.SelectOrdered(ctx, pinItems(), "Pick an item")
			})
			if !tm.WaitForOrExit("gamma") {
				_, err := tm.Result()
				goldenText(t, "01-not-shown", fmt.Sprintf("err: %v", err))
				return
			}
			goldenStyled(t, tm, "01-initial")
			tm.Type(termemu.KeyEnter)
			_, err := tm.Result()
			require.NoError(t, err)
		})
	}
}

// TestColorPin_Prompt pins the styled screen of a text prompt for each
// environment of the color matrix.
func TestColorPin_Prompt(t *testing.T) {
	t.Parallel()
	for _, ce := range colorEnvs() {
		t.Run(ce.name, func(t *testing.T) {
			t.Parallel()
			skipIfTERMIgnored(t, ce)
			tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Env: ce.env, ColorFromEnv: true}, func(ctx context.Context) (string, error) {
				return cmdio.RunPrompt(ctx, cmdio.PromptOptions{Label: "Workspace name"})
			})
			if !tm.WaitForOrExit("Workspace name") {
				_, err := tm.Result()
				goldenText(t, "01-not-shown", fmt.Sprintf("err: %v", err))
				return
			}
			typeKeys(tm, "dev")
			goldenStyled(t, tm, "01-typed")
			tm.Type(termemu.KeyEnter)
			_, err := tm.Result()
			require.NoError(t, err)
		})
	}
}

// TestColorPin_Spinner pins the styled screen of a running spinner for each
// environment of the color matrix. Only TERM=dumb gets no spinner; NO_COLOR
// keeps it, uncolored.
func TestColorPin_Spinner(t *testing.T) {
	t.Parallel()
	for _, ce := range colorEnvs() {
		t.Run(ce.name, func(t *testing.T) {
			t.Parallel()
			skipIfTERMIgnored(t, ce)
			stop := make(chan struct{})
			stopOnce := sync.OnceFunc(func() { close(stop) })
			t.Cleanup(stopOnce)
			tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Env: ce.env, ColorFromEnv: true, MapNewline: true}, func(ctx context.Context) (struct{}, error) {
				// The line comes before the spinner starts. A spinner frame drawn
				// first leaves the line on the frame's row, and the spinner never
				// redraws that row, so the golden could not converge.
				cmdio.LogString(ctx, "spinner started")
				sp := cmdio.NewSpinner(ctx)
				sp.Update("Working")
				<-stop
				sp.Close()
				return struct{}{}, nil
			})
			tm.WaitForScreen("spinner started")
			golden(t, tm, "01-running.styled.golden", func(*termemu.Snapshot) string { return blankSpinnerFrames(tm.SnapshotStyled()) })
			stopOnce()
			_, err := tm.Result()
			require.NoError(t, err)
		})
	}
}
