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

	"github.com/databricks/cli/bundle/deployplan"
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
	Command string

	// CLIVersion is the version of the CLI that printed the page.
	CLIVersion string

	// Bundle is the configuration as "bundle summary --output json" prints it
	// with --include-locations and --include-references: with sensitive values
	// redacted. It is embedded as it is.
	Bundle any

	// Plan is the deployment plan. It is nil for a command that does not
	// compute one. The page embeds only the part of it that it draws, see
	// [planForPage].
	Plan *deployplan.Plan
}

// pageData is the JSON the page embeds.
type pageData struct {
	Command    string    `json:"command"`
	CLIVersion string    `json:"cli_version"`
	Bundle     any       `json:"bundle"`
	Plan       *pagePlan `json:"plan,omitempty"`
}

// Render writes the page for data to w.
func Render(w io.Writer, data Data) error {
	embedded := pageData{
		Command:    data.Command,
		CLIVersion: data.CLIVersion,
		Bundle:     data.Bundle,
	}
	if data.Plan != nil {
		plan := planForPage(data.Plan)
		embedded.Plan = &plan
	}

	// Marshal escapes "<", ">" and "&", so no value can close the script
	// element the JSON is embedded in.
	encoded, err := json.Marshal(embedded)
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
