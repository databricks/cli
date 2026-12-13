// Package canvas renders a bundle as one self-contained HTML page: its
// resources grouped by product area, the references between them as arrows, and
// an inspector for the selected resource.
//
// The page loads nothing from the network. Its styles, scripts and data are
// inlined, and everything it shows is derived in the browser from the same JSON
// that "bundle summary --output json" prints.
package canvas

import (
	_ "embed"
	"encoding/json"
	"io"
	"strings"
)

var (
	//go:embed assets/canvas.html
	pageHTML string

	//go:embed assets/canvas.css
	pageCSS string

	//go:embed assets/canvas.js
	pageJS string
)

// Data is what the page shows.
type Data struct {
	// Command is the command that printed the page, for example "bundle summary".
	Command string `json:"command"`

	// CLIVersion is the version of the CLI that printed the page.
	CLIVersion string `json:"cli_version"`

	// Bundle is the configuration as "bundle summary --output json" prints it
	// with --include-locations and --include-references.
	Bundle any `json:"bundle"`

	// Plan is the deployment plan as "bundle plan --output json" prints it.
	// It is nil for a command that does not compute one.
	Plan any `json:"plan,omitempty"`
}

// Render writes the page for data to w.
func Render(w io.Writer, data Data) error {
	// Marshal escapes "<", ">" and "&", so no value can close the script
	// element the JSON is embedded in.
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}

	// A Replacer makes one pass over the template, so a marker that happens to
	// appear in the data or in a script is left alone.
	page := strings.NewReplacer(
		"/*__CSS__*/", pageCSS,
		"/*__JS__*/", pageJS,
		"/*__DATA__*/", string(encoded),
	).Replace(pageHTML)

	_, err = io.WriteString(w, page)
	return err
}
