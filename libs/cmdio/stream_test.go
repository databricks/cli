package cmdio

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const styledRed = "\x1b[31mhi\x1b[0m"

func streamContext(t *testing.T, out io.Writer) (context.Context, *cmdIO) {
	t.Helper()
	c := NewTestIOWith(nil, out, io.Discard, TestOptions{})
	return InContext(t.Context(), c), c
}

func TestStdoutStripsEscapesWithoutColorTerminal(t *testing.T) {
	var raw bytes.Buffer
	ctx, _ := streamContext(t, &raw)

	_, err := io.WriteString(Stdout(ctx), styledRed)
	require.NoError(t, err)
	assert.Equal(t, "hi", raw.String())
}

func TestStdoutPassesEscapeFreeWritesThrough(t *testing.T) {
	var raw bytes.Buffer
	ctx, _ := streamContext(t, &raw)

	n, err := Stdout(ctx).Write([]byte(`{"a":1}`))
	require.NoError(t, err)
	assert.Equal(t, 7, n)
	assert.Equal(t, `{"a":1}`, raw.String())
}

func TestStdoutKeepsEscapesOnColorTerminal(t *testing.T) {
	var raw bytes.Buffer
	ctx, _ := streamContext(t, FakeTTY(&raw))

	_, err := io.WriteString(Stdout(ctx), styledRed)
	require.NoError(t, err)
	assert.Contains(t, raw.String(), "\x1b[")
	assert.Contains(t, raw.String(), "hi")
}

// The wrapper must count as the stream it wraps, so that a Renderer built on
// it and the cmdIO's own color checks agree.
func TestStdoutAgreesWithRawStreamOnColor(t *testing.T) {
	for _, out := range []io.Writer{&bytes.Buffer{}, FakeTTY(&bytes.Buffer{})} {
		ctx, _ := streamContext(t, out)
		assert.Equal(t, SupportsColor(ctx, out), SupportsColor(ctx, Stdout(ctx)))
		assert.Equal(t, out, unwrapWriter(Stdout(ctx)))
	}
}

// Bubble Tea draws to the underlying stream, so a program given the wrapper
// writes its own escapes to the raw writer, unstripped.
type helloModel struct{}

func (helloModel) Init() tea.Cmd                         { return tea.Quit }
func (m helloModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (helloModel) View() tea.View                        { return tea.NewView("hello") }

func TestNewTeaProgramDrawsToUnderlyingStream(t *testing.T) {
	var raw bytes.Buffer
	ctx, _ := streamContext(t, &raw)

	_, err := NewTeaProgram(helloModel{}, strings.NewReader(""), Stdout(ctx), nil,
		tea.WithoutSignalHandler()).Run()
	require.NoError(t, err)
	assert.Contains(t, raw.String(), "\x1b[?25l", "hide-cursor is Bubble Tea's own escape and must survive")
}
