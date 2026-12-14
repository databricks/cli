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
	"html/template"
	"io"

	"github.com/databricks/cli/bundle/deployplan"
)

var (
	// pageHTML is a template: it inlines the fields of [pageParts].
	//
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
	Command    string     `json:"command"`
	CLIVersion string     `json:"cli_version"`
	Lanes      []pageLane `json:"lanes"`
	Bundle     any        `json:"bundle"`
	// Verbs holds the verb of each arrow's reference, keyed by its path.
	Verbs map[string]pageVerb `json:"verbs"`
	Plan  *pagePlan           `json:"plan,omitempty"`
}

// pageParts is what the template of the page inlines. The types tell the
// template that a part is already what its place in the page needs, so it is
// inlined as it is.
type pageParts struct {
	CSS  template.CSS
	JS   template.JS
	Data template.JS
}

// Render writes the page for data to w.
func Render(w io.Writer, data Data) error {
	verbs, err := verbsForPage(data.Bundle)
	if err != nil {
		return err
	}
	embedded := pageData{
		Command:    data.Command,
		CLIVersion: data.CLIVersion,
		Lanes:      lanesForPage(),
		Bundle:     data.Bundle,
		Verbs:      verbs,
	}
	if data.Plan != nil {
		plan, err := planForPage(data.Plan)
		if err != nil {
			return err
		}
		embedded.Plan = &plan
	}

	// Marshal escapes "<", ">" and "&", so no value can close the script
	// element the JSON is embedded in.
	encoded, err := json.Marshal(embedded)
	if err != nil {
		return err
	}

	page, err := template.New("canvas.html").Parse(pageHTML)
	if err != nil {
		return err
	}
	return page.Execute(w, pageParts{
		CSS:  template.CSS(pageCSS),
		JS:   template.JS(pageJS),
		Data: template.JS(encoded),
	})
}
