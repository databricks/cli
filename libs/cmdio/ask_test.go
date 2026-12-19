package cmdio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadLine(t *testing.T) {
	tests := []struct {
		name       string
		reader     io.Reader
		want       string
		wantErr    bool
		errContain string
	}{
		{
			name:   "basic line with LF",
			reader: strings.NewReader("hello\n"),
			want:   "hello",
		},
		{
			name:   "line with CRLF",
			reader: strings.NewReader("hello\r\n"),
			want:   "hello",
		},
		{
			name:   "line with only CR",
			reader: strings.NewReader("hello\r"),
			want:   "hello",
		},
		{
			name:   "empty line with LF",
			reader: strings.NewReader("\n"),
			want:   "",
		},
		{
			name:   "empty line with CRLF",
			reader: strings.NewReader("\r\n"),
			want:   "",
		},
		{
			name:   "line without newline at EOF",
			reader: strings.NewReader("hello"),
			want:   "hello",
		},
		{
			name:   "multi-line input stops at first newline",
			reader: strings.NewReader("hello\nworld\n"),
			want:   "hello",
		},
		{
			name:   "line with multiple CR characters",
			reader: strings.NewReader("hello\r\rworld\n"),
			want:   "helloworld",
		},
		{
			name:   "line with CR in middle",
			reader: strings.NewReader("hello\rworld\n"),
			want:   "helloworld",
		},
		{
			name:   "line with spaces and special chars",
			reader: strings.NewReader("hello world!@#$%\n"),
			want:   "hello world!@#$%",
		},
		{
			name:   "unicode characters",
			reader: strings.NewReader("hello 世界\n"),
			want:   "hello 世界",
		},
		{
			name:       "empty reader",
			reader:     strings.NewReader(""),
			want:       "",
			wantErr:    true,
			errContain: "EOF",
		},
		{
			name:       "reader with error",
			reader:     &errorReader{err: errors.New("read error")},
			want:       "",
			wantErr:    true,
			errContain: "read error",
		},
		{
			name:   "reader with error after some data",
			reader: &errorAfterNReader{data: []byte("hello"), n: 3, err: io.ErrUnexpectedEOF},
			want:   "hel",
		},
		{
			name:   "long line",
			reader: strings.NewReader(strings.Repeat("a", 1000) + "\n"),
			want:   strings.Repeat("a", 1000),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := readLine(test.reader)
			if test.wantErr {
				require.Error(t, err)
				if test.errContain != "" {
					assert.Contains(t, err.Error(), test.errContain)
				}
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, test.want, got)
		})
	}
}

// errorReader is a test helper that always returns an error
type errorReader struct {
	err error
}

func (e *errorReader) Read(p []byte) (n int, err error) {
	return 0, e.err
}

// errorAfterNReader is a test helper that returns data for n reads, then returns an error
type errorAfterNReader struct {
	data  []byte
	n     int
	count int
	err   error
}

func (e *errorAfterNReader) Read(p []byte) (n int, err error) {
	if e.count >= e.n {
		return 0, e.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if e.count < len(e.data) {
		p[0] = e.data[e.count]
		e.count++
		return 1, nil
	}
	return 0, e.err
}

func TestAskYesOrNo(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "y", input: "y\n", want: true},
		{name: "yes", input: "yes\n", want: true},
		{name: "Y", input: "Y\n", want: true},
		{name: "YES", input: "YES\n", want: true},
		{name: "Yes", input: "Yes\n", want: true},
		{name: "y with surrounding whitespace", input: "  y  \n", want: true},
		{name: "yes with CRLF", input: "yes\r\n", want: true},
		{name: "empty", input: "\n", want: false},
		{name: "n", input: "n\n", want: false},
		{name: "no", input: "no\n", want: false},
		{name: "yeah", input: "yeah\n", want: false},
		{name: "gibberish", input: "foobar\n", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			ctx = InContext(ctx, NewIO(ctx, flags.OutputText, strings.NewReader(tt.input), io.Discard, io.Discard, "", ""))
			got, err := AskYesOrNo(ctx, "Proceed?")
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAskCancelable(t *testing.T) {
	ctx := t.Context()
	ctx = InContext(ctx, NewIO(ctx, flags.OutputText, strings.NewReader("answer\n"), io.Discard, io.Discard, "", ""))
	got, err := AskCancelable(ctx, "Question", "")
	require.NoError(t, err)
	assert.Equal(t, "answer", got)
}

func TestAskCancelable_ReadError(t *testing.T) {
	ctx := t.Context()
	ctx = InContext(ctx, NewIO(ctx, flags.OutputText, strings.NewReader(""), io.Discard, io.Discard, "", ""))
	_, err := AskCancelable(ctx, "Question", "")
	assert.ErrorIs(t, err, io.EOF)
}

func TestAskCancelable_Canceled(t *testing.T) {
	// The pipe is never written to, so the read blocks until ctx is done.
	stdin, _ := io.Pipe()
	defer stdin.Close()
	ctx, cancel := context.WithCancel(t.Context())
	ctx = InContext(ctx, NewIO(ctx, flags.OutputText, stdin, io.Discard, io.Discard, "", ""))
	cancel()
	_, err := AskCancelable(ctx, "Question", "")
	assert.ErrorIs(t, err, context.Canceled)
}

// slowWriter takes delay to write.
type slowWriter struct {
	delay time.Duration
}

func (w slowWriter) Write(p []byte) (int, error) {
	time.Sleep(w.delay)
	return len(p), nil
}

// The time of the answer starts when the question's write returns, so an
// answer that was there before the question is read at once even when the
// write is slow.
func TestAskCancelableAfterQuestion_StartsAfterTheQuestion(t *testing.T) {
	const delay = 200 * time.Millisecond
	ctx := t.Context()
	ctx = InContext(ctx, NewIO(ctx, flags.OutputText, strings.NewReader("answer\n"), io.Discard, slowWriter{delay}, "", ""))
	start := time.Now()
	got, after, err := AskCancelableAfterQuestion(ctx, "Question", "")
	require.NoError(t, err)
	assert.Equal(t, "answer", got)
	assert.GreaterOrEqual(t, time.Since(start), delay)
	assert.Less(t, after, delay)
}

func TestAskEscapesControlCharactersInQuestion(t *testing.T) {
	const question = "Delete \x1b[1mjob\x1b[0m 'a\x1b]0;t\x07\x1b[2J\rb'?"
	const text = `Delete job 'a\u001b]0;t\u0007\u001b[2J\rb'?: `

	for _, tc := range []struct {
		name    string
		opts    TestOptions
		colored bool
	}{
		// As when a line prompt is asked: the CLI's own styling is kept.
		{
			name:    "color terminal",
			opts:    TestOptions{PromptSupported: true},
			colored: true,
		},
		// Without color the styling is removed rather than shown as text.
		{
			name: "no color",
			opts: TestOptions{PromptSupported: true, NoColor: true},
		},
		{
			name: "stderr redirected",
			opts: TestOptions{StdinTTY: true, StdoutTTY: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			ctx := InContext(t.Context(), NewTestIOWith(strings.NewReader("\n"), io.Discard, &stderr, tc.opts))
			_, err := Ask(ctx, question, "")
			require.NoError(t, err)

			// The stderr writer re-encodes SGR for the stream's profile, so the
			// text and the style are checked separately.
			assert.Equal(t, text, ansi.Strip(stderr.String()))
			assert.Equal(t, tc.colored, strings.Contains(stderr.String(), "\x1b[1mjob"), "style kept: %q", stderr.String())
		})
	}
}
