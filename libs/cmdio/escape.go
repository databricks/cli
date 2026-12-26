package cmdio

import (
	"io"
	"strings"
	"text/template"

	"github.com/databricks/cli/libs/textutil"
)

// executeTemplate executes t on data and writes the result to w with terminal
// control characters escaped. What a template prints mostly comes from an API
// response, and text/template (unlike the JSON encoder) writes strings as they
// are. The rendered text is escaped rather than data, so that everything the
// template prints is covered: fields, method results, template functions.
// keepColors says whether the template or the values the CLI styled for it can
// have colors in them; see escapeComposed.
func executeTemplate(t *template.Template, w io.Writer, data any, keepColors bool) error {
	var rendered strings.Builder
	err := t.Execute(&rendered, data)
	// As when executing on w itself, what was rendered before an error is written.
	if _, writeErr := io.WriteString(w, escapeComposed(rendered.String(), keepColors)); err == nil {
		err = writeErr
	}
	return err
}

// escapeComposed escapes terminal control characters in text the CLI composed
// from its own text and other values, such as a name from an API response. The
// CLI's own colors and styles are part of the text and cannot be told from those
// in a value, so with colors on they are kept, and with colors off they are
// removed rather than shown as escapes.
func escapeComposed(s string, keepColors bool) string {
	if keepColors {
		return textutil.EscapeControlKeepColors(s)
	}
	return textutil.EscapeControlStripColors(s)
}
