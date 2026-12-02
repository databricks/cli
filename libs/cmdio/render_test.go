package cmdio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/provisioning"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testCase struct {
	name           string
	v              any
	outputFormat   flags.Output
	headerTemplate string
	template       string
	expected       string
	errMessage     string
}

var dummyWorkspace1 = provisioning.Workspace{
	WorkspaceId:   123,
	WorkspaceName: "abc",
}

var dummyWorkspace2 = provisioning.Workspace{
	WorkspaceId:   456,
	WorkspaceName: "def",
}

type dummyIterator struct {
	items []*provisioning.Workspace
}

func (d *dummyIterator) HasNext(_ context.Context) bool {
	return len(d.items) > 0
}

func (d *dummyIterator) Next(ctx context.Context) (*provisioning.Workspace, error) {
	if !d.HasNext(ctx) {
		return nil, errors.New("no more items")
	}
	item := d.items[0]
	d.items = d.items[1:]
	return item, nil
}

func makeWorkspaces(count int) []*provisioning.Workspace {
	res := make([]*provisioning.Workspace, 0, count)
	next := []*provisioning.Workspace{&dummyWorkspace1, &dummyWorkspace2}
	for range count {
		n := next[0]
		next = append(next[1:], n)
		res = append(res, n)
	}
	return res
}

func makeIterator(count int) listing.Iterator[*provisioning.Workspace] {
	items := make([]*provisioning.Workspace, 0, count)
	items = append(items, makeWorkspaces(count)...)
	return &dummyIterator{
		items: items,
	}
}

func makeBigOutput(count int) string {
	res := bytes.Buffer{}
	for _, ws := range makeWorkspaces(count) {
		fmt.Fprintf(&res, "%d  %s\n", ws.WorkspaceId, ws.WorkspaceName)
	}
	return res.String()
}

func must[T any](a T, e error) T {
	if e != nil {
		panic(e)
	}
	return a
}

// makeTestCases builds the table fresh on every call. The Workspace_Iterator
// rows wrap a stateful *dummyIterator that's consumed by Next; sharing one
// across iterations of TestRender (which `go test -count=N` does) makes the
// second run see an empty iterator and the test fails.
func makeTestCases() []testCase {
	return []testCase{
		{
			name:           "Workspace with header and template",
			v:              dummyWorkspace1,
			outputFormat:   flags.OutputText,
			headerTemplate: "id\tname",
			template:       "{{.WorkspaceId}}\t{{.WorkspaceName}}",
			expected: `id   name
123  abc`,
		},
		{
			name:         "Workspace with no header and template",
			v:            dummyWorkspace1,
			outputFormat: flags.OutputText,
			template:     "{{.WorkspaceId}}\t{{.WorkspaceName}}",
			expected:     `123  abc`,
		},
		{
			name:         "Workspace with control characters and template",
			v:            provisioning.Workspace{WorkspaceId: 1, WorkspaceName: "a\x1b]0;t\x07\x1b[2J\rb"},
			outputFormat: flags.OutputText,
			template:     "{{.WorkspaceId}}\t{{.WorkspaceName}}",
			expected:     `1  a\u001b]0;t\u0007\u001b[2J\rb`,
		},
		{
			name:         "Workspace Iterator with control characters and template",
			v:            &dummyIterator{items: []*provisioning.Workspace{{WorkspaceId: 1, WorkspaceName: "a\x1b[2J\rb"}}},
			outputFormat: flags.OutputText,
			template:     "{{range .}}{{.WorkspaceId}}\t{{.WorkspaceName}}\n{{end}}",
			expected:     `1  a\u001b[2J\rb` + "\n",
		},
		{
			// 20 items fill the iterator renderer's buffer, which is then flushed.
			name: "Workspace Iterator with control characters in a full batch",
			v: &dummyIterator{items: append(
				[]*provisioning.Workspace{{WorkspaceId: 1, WorkspaceName: "a\x1b[2J\rb"}},
				makeWorkspaces(19)...,
			)},
			outputFormat: flags.OutputText,
			template:     "{{range .}}{{.WorkspaceId}}\t{{.WorkspaceName}}\n{{end}}",
			expected:     `1    a\u001b[2J\rb` + "\n" + makeBigOutput(19),
		},
		{
			name:         "Workspace with control characters as JSON",
			v:            provisioning.Workspace{WorkspaceId: 1, WorkspaceName: "a\x1b[2J\rb"},
			outputFormat: flags.OutputJSON,
			template:     "{{.WorkspaceId}}\t{{.WorkspaceName}}",
			expected: `{
  "workspace_id": 1,
  "workspace_name": "a\u001b[2J\rb"
}
`,
		},
		{
			name:         "Workspace with no header and no template",
			v:            dummyWorkspace1,
			outputFormat: flags.OutputText,
			expected: `{
  "workspace_id": 123,
  "workspace_name": "abc"
}
`,
		},
		{
			name:           "Workspace Iterator with header and template",
			v:              makeIterator(2),
			outputFormat:   flags.OutputText,
			headerTemplate: "id\tname",
			template:       "{{range .}}{{.WorkspaceId}}\t{{.WorkspaceName}}\n{{end}}",
			expected: `id   name
123  abc
456  def
`,
		},
		{
			name:         "Workspace Iterator with no header and template",
			v:            makeIterator(2),
			outputFormat: flags.OutputText,
			template:     "{{range .}}{{.WorkspaceId}}\t{{.WorkspaceName}}\n{{end}}",
			expected: `123  abc
456  def
`,
		},
		{
			name:         "Workspace Iterator with no header and no template",
			v:            makeIterator(2),
			outputFormat: flags.OutputText,
			expected:     string(must(json.MarshalIndent(makeWorkspaces(2), "", "  "))) + "\n",
		},
		{
			name:           "Big Workspace Iterator with template",
			v:              makeIterator(234),
			outputFormat:   flags.OutputText,
			headerTemplate: "id\tname",
			template:       "{{range .}}{{.WorkspaceId}}\t{{.WorkspaceName}}\n{{end}}",
			expected:       "id   name\n" + makeBigOutput(234),
		},
		{
			name:         "Big Workspace Iterator with no template",
			v:            makeIterator(234),
			outputFormat: flags.OutputText,
			expected:     string(must(json.MarshalIndent(makeWorkspaces(234), "", "  "))) + "\n",
		},
		{
			name:         "io.Reader",
			v:            strings.NewReader("a test"),
			outputFormat: flags.OutputText,
			expected:     "a test",
		},
		{
			name:         "io.Reader",
			v:            strings.NewReader("a test"),
			outputFormat: flags.OutputJSON,
			errMessage:   "json output not supported",
		},
	}
}

// TestRenderJSONColorGate verifies defaultRenderer.renderJson honors the
// stdout TTY/color capabilities directly.
func TestRenderJSONColorGate(t *testing.T) {
	tests := []struct {
		name        string
		stdoutIsTTY bool
		color       bool
		wantANSI    bool
	}{
		{"tty with color", true, true, true},
		{"tty without color", true, false, false},
		{"no tty with color", false, true, false},
		{"no tty no color", false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := &bytes.Buffer{}
			c := &cmdIO{
				capabilities: withEnv(Capabilities{stdoutIsTTY: tt.stdoutIsTTY}, colorEnviron(tt.color)...),
				outputFormat: flags.OutputJSON,
				out:          out,
				err:          out,
			}
			ctx := InContext(t.Context(), c)
			require.NoError(t, Render(ctx, dummyWorkspace1))

			s := out.String()
			if tt.wantANSI {
				assert.Contains(t, s, ansiBoldBlue)
				assert.Contains(t, s, ansiCyan)
			} else {
				assert.NotContains(t, s, "\x1b[")
				want, err := json.MarshalIndent(dummyWorkspace1, "", "  ")
				require.NoError(t, err)
				assert.Equal(t, string(want)+"\n", s)
			}
		})
	}
}

func TestRenderJSONBytes(t *testing.T) {
	// A >2^53 integer, non-alphabetical keys, and an unescaped '<' that all
	// survive: RenderJSONBytes must not decode the value (which would round the
	// integer to a float64, sort the keys, and escape the '<').
	raw := []byte(`{"job_id":18000000000000000123,"name":"a<b"}`)
	want := "{\n  \"job_id\": 18000000000000000123,\n  \"name\": \"a<b\"\n}\n"

	ctx, out := NewTestContextWithStdout(t.Context())
	require.NoError(t, RenderJSONBytes(ctx, raw))
	assert.Equal(t, want, out.String())
}

func TestRenderJSONBytesColorGate(t *testing.T) {
	raw := []byte(`{"n":1}`)
	for _, tt := range []struct {
		name        string
		stdoutIsTTY bool
		color       bool
		wantANSI    bool
	}{
		{"tty with color", true, true, true},
		{"no tty with color", false, true, false},
		{"tty without color", true, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := &bytes.Buffer{}
			c := &cmdIO{
				capabilities: withEnv(Capabilities{stdoutIsTTY: tt.stdoutIsTTY}, colorEnviron(tt.color)...),
				out:          out,
				err:          out,
			}
			require.NoError(t, RenderJSONBytes(InContext(t.Context(), c), raw))
			if tt.wantANSI {
				assert.Contains(t, out.String(), "\x1b[")
			} else {
				assert.NotContains(t, out.String(), "\x1b[")
			}
		})
	}
}

func TestRenderJSONBytesInvalid(t *testing.T) {
	ctx, _ := NewTestContextWithStdout(t.Context())
	assert.Error(t, RenderJSONBytes(ctx, []byte("not json")))
}

func TestRender(t *testing.T) {
	for _, c := range makeTestCases() {
		t.Run(c.name, func(t *testing.T) {
			output := &bytes.Buffer{}
			ctx := t.Context()
			cmdIO := NewIO(ctx, c.outputFormat, nil, output, output, c.headerTemplate, c.template)
			ctx = InContext(ctx, cmdIO)
			var err error
			if vv, ok := c.v.(listing.Iterator[*provisioning.Workspace]); ok {
				err = RenderIterator(ctx, vv)
			} else {
				err = Render(ctx, c.v)
			}
			if c.errMessage != "" {
				assert.ErrorContains(t, err, c.errMessage)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, c.expected, output.String())
			}
		})
	}
}

// colorEnviron is the environment for a terminal stream that should or
// should not be colored.
func colorEnviron(color bool) []string {
	if color {
		return []string{"TERM=xterm-256color"}
	}
	return []string{"TERM=xterm-256color", "NO_COLOR=1"}
}

// writeRecorder records each Write call separately.
type writeRecorder struct {
	writes []string
}

func (w *writeRecorder) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

func TestRenderDiagnosticsWritesEachDiagnosticOnce(t *testing.T) {
	var stderr writeRecorder
	ctx := InContext(t.Context(), NewTestIOWith(nil, io.Discard, &stderr, TestOptions{}))

	err := RenderDiagnostics(ctx, diag.Diagnostics{
		{
			Severity: diag.Error,
			Summary:  "cannot create resources.clusters.foo",
			Detail:   "detail",
		},
		{
			Severity: diag.Warning,
			Summary:  "something to note",
		},
	})
	require.NoError(t, err)

	// Each diagnostic, including its trailing newlines, reaches stderr in one
	// Write call.
	assert.Equal(t, []string{
		"Error: cannot create resources.clusters.foo\n\ndetail\n\n",
		"Warning: something to note\n\n",
	}, stderr.writes)
}
