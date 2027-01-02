package cmdio_test

import (
	"bytes"
	"context"
	"io"
	"runtime"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/textutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ttyContext(t *testing.T) context.Context {
	t.Helper()
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	return ctx
}

func noColorContext(t *testing.T) context.Context {
	t.Helper()
	return cmdio.MockDiscard(t.Context())
}

func TestColorHelpersEmitSGRWhenEnabled(t *testing.T) {
	ctx := ttyContext(t)

	cases := []struct {
		name string
		got  string
		want string
	}{
		{"Bold", cmdio.Bold(ctx, "id"), "\x1b[1mid\x1b[0m"},
		{"Faint", cmdio.Faint(ctx, "hint"), "\x1b[2mhint\x1b[0m"},
		{"Italic", cmdio.Italic(ctx, "em"), "\x1b[3mem\x1b[0m"},
		{"Underline", cmdio.Underline(ctx, "link"), "\x1b[4mlink\x1b[0m"},
		{"Red", cmdio.Red(ctx, "hello"), "\x1b[31mhello\x1b[0m"},
		{"Green", cmdio.Green(ctx, "ok"), "\x1b[32mok\x1b[0m"},
		{"Yellow", cmdio.Yellow(ctx, "warn"), "\x1b[33mwarn\x1b[0m"},
		{"Blue", cmdio.Blue(ctx, "info"), "\x1b[34minfo\x1b[0m"},
		{"Magenta", cmdio.Magenta(ctx, "trace"), "\x1b[35mtrace\x1b[0m"},
		{"Cyan", cmdio.Cyan(ctx, "debug"), "\x1b[36mdebug\x1b[0m"},
		{"HiBlack", cmdio.HiBlack(ctx, "dim"), "\x1b[90mdim\x1b[0m"},
		{"HiBlue", cmdio.HiBlue(ctx, "APP"), "\x1b[94mAPP\x1b[0m"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.got)
		})
	}
}

func TestColorHelpersReturnPlainWhenDisabled(t *testing.T) {
	ctx := noColorContext(t)

	assert.Equal(t, "hello", cmdio.Red(ctx, "hello"))
	assert.Equal(t, "warn", cmdio.Yellow(ctx, "warn"))
}

// Mutator/library code paths can run with a bare context (e.g. inside a unit
// test that calls bundle.Apply with t.Context()). The helpers must degrade
// to plain text rather than panic.
func TestColorHelpersDoNotPanicWithoutCmdIO(t *testing.T) {
	ctx := t.Context()

	assert.Equal(t, "hello", cmdio.Red(ctx, "hello"))
	assert.Equal(t, "ok", cmdio.Green(ctx, "ok"))
	assert.Equal(t, "label: ", cmdio.Cyan(ctx, "label: "))
}

func TestWidth(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"empty", "", 0},
		{"ascii", "hello", 5},
		{"ansi wrapped", "\x1b[1mhello\x1b[0m", 5},
		{"nested ansi", "\x1b[1m\x1b[36mid\x1b[0m", 2},
		{"fullwidth latin", "ＮＡＭＥ", 8},
		{"emoji", "🚀", 2},
		{"ansi wrapped fullwidth", "\x1b[36mＣＬＩ\x1b[0m", 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, cmdio.Width(c.in))
		})
	}
}

func TestPadRight(t *testing.T) {
	cases := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{"pads ascii", "hi", 5, "hi   "},
		{"exact width unchanged", "hello", 5, "hello"},
		{"over width unchanged", "toolong", 3, "toolong"},
		{"measures past ansi", "\x1b[1mhi\x1b[0m", 5, "\x1b[1mhi\x1b[0m   "},
		{"counts wide glyphs", "ＣＬＩ", 8, "ＣＬＩ  "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, cmdio.PadRight(c.in, c.n))
		})
	}
}

func TestPadLeft(t *testing.T) {
	cases := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{"pads ascii", "hi", 5, "   hi"},
		{"exact width unchanged", "hello", 5, "hello"},
		{"over width unchanged", "toolong", 3, "toolong"},
		{"measures past ansi", "\x1b[1mhi\x1b[0m", 5, "   \x1b[1mhi\x1b[0m"},
		{"counts wide glyphs", "ＣＬＩ", 8, "  ＣＬＩ"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, cmdio.PadLeft(c.in, c.n))
		})
	}
}

func TestNewRendererStripsWhenNoColor(t *testing.T) {
	ctx := noColorContext(t)

	// A bytes.Buffer is never a TTY, so output through the renderer must carry
	// no escapes, whether styles render color themselves or not.
	var buf bytes.Buffer
	r, color := cmdio.NewRenderer(ctx, &buf)
	assert.False(t, color)
	assert.Equal(t, colorprofile.NoTTY, r.Profile())
	var styled strings.Builder
	_, _ = r.Writer(&styled).Write([]byte(r.NewStyle().Bold(true).Render("hi")))
	assert.Equal(t, "hi", styled.String())

	// Strings styled outside the renderer are stripped at write time too.
	n, err := io.Copy(r.Writer(&buf), strings.NewReader("\x1b[1mbold\x1b[0m "+cmdio.Hyperlink("https://h.test", "link")))
	require.NoError(t, err)
	assert.Equal(t, int64(len("\x1b[1mbold\x1b[0m "+cmdio.Hyperlink("https://h.test", "link"))), n)
	assert.Equal(t, "bold link", buf.String())
}

func TestLightDark(t *testing.T) {
	light, dark := lipgloss.Color("#ffffff"), lipgloss.Color("#000000")
	assert.Equal(t, dark, cmdio.LightDark(true)(light, dark))
	assert.Equal(t, light, cmdio.LightDark(false)(light, dark))
}

func TestNewRendererUsesDecidedProfile(t *testing.T) {
	// The test terminal is pinned to TERM=xterm-256color, so the renderer gets
	// that depth from cmdio rather than probing the writer, which is a buffer.
	// termenv ignores TERM on Windows and reports TrueColor for a terminal.
	want := colorprofile.ANSI256
	if runtime.GOOS == "windows" {
		want = colorprofile.TrueColor
	}
	r, color := cmdio.NewRenderer(ttyContext(t), cmdio.FakeTTY(&bytes.Buffer{}))
	assert.True(t, color)
	assert.Equal(t, want, r.Profile())

	r, color = cmdio.NewRenderer(noColorContext(t), &bytes.Buffer{})
	assert.False(t, color)
	assert.Equal(t, colorprofile.NoTTY, r.Profile())
}

func TestRenderFuncMap(t *testing.T) {
	ctx := ttyContext(t)
	fm := cmdio.RenderFuncMap(ctx)

	for _, name := range []string{"red", "green", "blue", "yellow", "magenta", "cyan", "bold", "faint", "italic", "underline"} {
		_, ok := fm[name].(func(string, ...any) string)
		assert.True(t, ok, "FuncMap missing %q or wrong signature", name)
	}

	red := fm["red"].(func(string, ...any) string)
	assert.Equal(t, "\x1b[31mhi 1\x1b[0m", red("%s %d", "hi", 1))
	assert.Equal(t, "\x1b[31mhi\x1b[0m", red("hi"))
}

func TestColorHelpersStyleEachLine(t *testing.T) {
	ctx := ttyContext(t)
	const yellow, reset = "\x1b[33m", "\x1b[0m"

	assert.Equal(t, yellow+"one"+reset, cmdio.Yellow(ctx, "one"))
	assert.Equal(t, yellow+"one"+reset+"\n\n"+yellow+"two"+reset+"\n", cmdio.Yellow(ctx, "one\n\ntwo\n"))
	assert.Equal(t, yellow+"one"+reset+"\r\n"+yellow+"two\r"+reset, cmdio.Yellow(ctx, "one\r\ntwo\r"))
	assert.Equal(t, yellow+"one"+reset+"\t\t"+yellow+"two"+reset+"\n"+yellow+"three"+reset, cmdio.Yellow(ctx, "one\t\ttwo\nthree"))
	// So that the text is unchanged when it is written to the terminal.
	assert.Equal(t, cmdio.Yellow(ctx, "one\ntwo"), textutil.EscapeControlKeepColors(cmdio.Yellow(ctx, "one\ntwo")))
	assert.Equal(t, cmdio.Yellow(ctx, "a\tb"), textutil.EscapeControlKeepColors(cmdio.Yellow(ctx, "a\tb")))
}
