package airio

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Palette holds the lipgloss styles for the single-run view. Two layers: a
// neutral ramp for chrome and text, and an accent palette for syntax and data.
// All styles come from one renderer, so they honor its color profile (Ascii
// under --no-color / non-TTY, which strips every escape).
type Palette struct {
	N7  lipgloss.Style // dim: block indicator, empty progress, command-block "|"
	N8  lipgloss.Style // muted: field labels
	N12 lipgloss.Style // content: config and metadata values, percent

	Border lipgloss.Style // box borders and titles

	Blue  lipgloss.Style // yaml keys and hyperlinks
	Green lipgloss.Style // success status and progress fill
	Amber lipgloss.Style // in-progress status
	Red   lipgloss.Style // failed status
}

func NewPalette(r *lipgloss.Renderer) Palette {
	fg := func(hex string) lipgloss.Style { return r.NewStyle().Foreground(lipgloss.Color(hex)) }
	return Palette{
		N7:     fg("#6E6E70"),
		N8:     fg("#8C8A86"),
		N12:    fg("#F9F7F4"), // Oat Light
		Border: fg("#B7A8E8"), // light purple (box borders and titles)
		Blue:   fg("#8FB3DC"),
		Green:  fg("#74C39A"),
		Amber:  fg("#DCAA5C"),
		Red:    fg("#D9756B"),
	}
}

// Link renders label as an OSC 8 terminal hyperlink to url in the given style
// (underlined). With color off (or no url) it is just the styled label so the
// box stays aligned; the URLs remain available in JSON output.
func Link(colorOn bool, style lipgloss.Style, label, url string) string {
	if !colorOn || url == "" {
		return style.Render(label)
	}
	// Wrap the already-styled label in the hyperlink. Passing the OSC 8 escape
	// through lipgloss.Render instead corrupts it: lipgloss re-styles each rune
	// and splits the "\x1b]8;;" introducer, so the terminal can't parse the
	// sequence and prints it literally.
	return termenv.Hyperlink(url, style.Underline(true).Render(label))
}
