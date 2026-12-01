package cmdio

import (
	"bytes"
	"context"
	"io"
	"sync"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// This file owns how cmdio colors styled output: which color profile a writer
// gets (NewRenderer), stripping or downsampling at write time (Renderer.Writer),
// and the Color, LightDark and Hyperlink helpers whose
// lipgloss counterparts change shape in v2. Callers still use lipgloss.Style
// and lipgloss.Width directly.
//
// Callers write styled strings through Renderer.Writer because that is where
// lipgloss v2 applies the profile: v2 styles always emit full-color SGR.

// Color is a color value accepted by lipgloss styles: lipgloss.TerminalColor
// on v1, image/color.Color on v2. Palettes and signatures use it instead of the
// concrete lipgloss.Color string type, which v2 turns into a function.
type Color = lipgloss.TerminalColor

// Renderer carries the color profile for output written to a specific writer.
type Renderer struct {
	lg      *lipgloss.Renderer
	profile colorprofile.Profile
}

// NewRenderer returns a renderer targeting w, along with whether w supports
// color. The profile is the one cmdio decided for terminal streams (see
// Capabilities.withTerminalColor), so styles agree with the color helpers.
// When w doesn't support color, styles minted from the renderer emit no SGR
// escapes and output written through Writer has all escape sequences stripped.
func NewRenderer(ctx context.Context, w io.Writer) (*Renderer, bool) {
	color := SupportsColor(ctx, w)
	return rendererFor(w, fromContext(ctx).capabilities, color), color
}

// rendererFor returns the renderer for w, a stream of c, colored when color is
// true. The profile comes from c's capability flags, not from probing w, so
// test writers count as the terminals they stand for; w only ties the renderer
// to the stream it styles for.
func rendererFor(w io.Writer, c Capabilities, color bool) *Renderer {
	profile := colorprofile.NoTTY
	termProfile := termenv.Ascii
	if color {
		profile = colorprofileFromTermenv(c.termProfile)
		termProfile = c.termProfile
	}
	// WithProfile keeps termenv from probing w and the process environment at
	// construction; SetColorProfile is what lipgloss styles consult.
	lg := lipgloss.NewRenderer(w, termenv.WithProfile(termProfile))
	lg.SetColorProfile(termProfile)
	return &Renderer{lg: lg, profile: profile}
}

// NewStyle returns a style whose colors are rendered for this renderer.
func (r *Renderer) NewStyle() lipgloss.Style {
	return r.lg.NewStyle()
}

// Profile returns the renderer's color profile. On v1, styles minted from the
// renderer already render at it; Writer only acts when color is off.
func (r *Renderer) Profile() colorprofile.Profile {
	return r.profile
}

// Writer wraps w so styled strings written to it match the renderer's profile.
// When color is off it strips every escape sequence. When color is on it
// passes output through unchanged: on v1, styles minted from this renderer
// already render at its profile. (On v2 the writer always downsamples.)
//
// Stripping works per Write call, as colorprofile.Writer does, so an escape
// sequence split across two writes leaks its tail. Write whole styled strings.
func (r *Renderer) Writer(w io.Writer) io.Writer {
	if r.profile != colorprofile.NoTTY {
		return w
	}
	return &profileWriter{w: w, profile: r.profile}
}

// LightDark returns a function picking the light or dark variant of a color,
// mirroring lipgloss v2's LightDark.
func LightDark(isDark bool) func(light, dark Color) Color {
	return func(light, dark Color) Color {
		if isDark {
			return dark
		}
		return light
	}
}

// HasDarkBackground reports whether the terminal on stdout has a dark
// background, queried at most once. It defaults to true when stdout isn't a
// terminal that can be queried, even if stderr is one.
var HasDarkBackground = sync.OnceValue(lipgloss.HasDarkBackground)

// Hyperlink wraps label in an OSC 8 terminal hyperlink to url. Callers decide
// whether the target supports it; output written through a color-less
// Renderer.Writer has the escape stripped.
func Hyperlink(url, label string) string {
	const osc8, st = "\x1b]8;;", "\x1b\\"
	return osc8 + url + st + label + osc8 + st
}

// colorprofileFromTermenv maps the termenv profile lipgloss v1 renders with to
// the colorprofile profile Renderer.Profile reports.
func colorprofileFromTermenv(p termenv.Profile) colorprofile.Profile {
	switch p {
	case termenv.TrueColor:
		return colorprofile.TrueColor
	case termenv.ANSI256:
		return colorprofile.ANSI256
	case termenv.ANSI:
		return colorprofile.ANSI
	default:
		return colorprofile.Ascii
	}
}

// profileWriter rewrites b for profile before writing it to w and reports the
// count in terms of the caller's bytes. colorprofile.Writer reports the length
// of the rewritten output, which io.Copy and friends would treat as a short
// write whenever escapes were stripped.
type profileWriter struct {
	w       io.Writer
	profile colorprofile.Profile
}

func (p *profileWriter) Write(b []byte) (int, error) {
	var buf bytes.Buffer
	if _, err := (&colorprofile.Writer{Forward: &buf, Profile: p.profile}).Write(b); err != nil {
		return 0, err
	}
	out := buf.Bytes()
	// Nothing was rewritten, so the inner count maps onto b and a short write
	// stays reportable as one.
	if bytes.Equal(out, b) {
		return p.w.Write(b)
	}
	// Once escapes were rewritten a partial inner count has no position in b,
	// so an error reports nothing written rather than a misleading offset.
	if _, err := p.w.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}
