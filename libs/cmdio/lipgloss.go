package cmdio

import (
	"bytes"
	"context"
	"image/color"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/databricks/cli/libs/textutil"
	"github.com/muesli/termenv"
)

// This file owns how cmdio colors styled output: which color profile a writer
// gets (NewRenderer), stripping or downsampling at write time (Renderer.Writer
// and Renderer.Render), and the Color, LightDark and Hyperlink helpers.
// Callers still use lipgloss.Style and lipgloss.Width directly.
//
// Callers write styled strings through Renderer.Writer because that is where
// the profile is applied: lipgloss v2 styles always emit full-color SGR.
// Bubble Tea programs get a profile via tea.WithColorProfile (see
// teaprogram.go).

// Color is a color value accepted by lipgloss styles. Any image/color.Color
// works; lipgloss.Color returns one.
type Color = color.Color

// Renderer carries the color profile for output written to a specific writer.
type Renderer struct {
	profile colorprofile.Profile
}

// NewRenderer returns a renderer targeting w, along with whether w supports
// color. When it does not (NO_COLOR, TERM=dumb, or w is piped or redirected)
// output written through Writer has all escape sequences stripped. Otherwise
// the profile is the one cmdio decided for terminal streams (see
// Capabilities.withTerminalColor), so styles agree with the color helpers.
func NewRenderer(ctx context.Context, w io.Writer) (*Renderer, bool) {
	color := SupportsColor(ctx, w)
	return rendererFor(fromContext(ctx).capabilities, color), color
}

// rendererFor returns the renderer for a stream of c that is colored when
// color is true. cmdIO's own streams decide color from their capability flags
// rather than from the writer, so test writers count as the terminals they
// stand for.
func rendererFor(c Capabilities, color bool) *Renderer {
	if !color {
		return &Renderer{profile: colorprofile.NoTTY}
	}
	return &Renderer{profile: colorprofileFromTermenv(c.termProfile)}
}

// colorprofileFromTermenv maps a termenv profile to the colorprofile one
// lipgloss v2 and Bubble Tea use.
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

// NewStyle returns a style to be written through this renderer's Writer.
func (r *Renderer) NewStyle() lipgloss.Style {
	return lipgloss.NewStyle()
}

// Profile returns the color profile output is downsampled to.
func (r *Renderer) Profile() colorprofile.Profile {
	return r.profile
}

// Writer wraps w so styled strings written to it are downsampled to the
// renderer's profile; when color is off it strips every escape sequence.
//
// Downsampling works per Write call, as colorprofile.Writer does, so an escape
// sequence split across two writes leaks its tail. Write whole styled strings.
func (r *Renderer) Writer(w io.Writer) io.Writer {
	return &profileWriter{w: w, profile: r.profile}
}

// Render downsamples an already-styled string to the renderer's profile.
func (r *Renderer) Render(s string) string {
	var b strings.Builder
	_, _ = r.Writer(&b).Write([]byte(s))
	return b.String()
}

// LightDark returns a function picking the light or dark variant of a color.
// It is lipgloss.LightDark; callers go through cmdio so palettes don't depend
// on the lipgloss major version.
func LightDark(isDark bool) func(light, dark Color) Color {
	return lipgloss.LightDark(isDark)
}

// Hyperlink wraps label in an OSC 8 terminal hyperlink to url. Callers decide
// whether the target supports it; output written through a color-less
// Renderer.Writer has the escape stripped. url and label often come from an API
// response, so control characters in label other than colors and styles are
// escaped. A control character in url (or a byte that is not valid UTF-8, which
// can be one to the terminal) would end the sequence early and let the rest of
// url act on the terminal, so such a url gets no link: label is returned alone.
func Hyperlink(url, label string) string {
	label = textutil.EscapeControlKeepColors(label)
	if !utf8.ValidString(url) || strings.ContainsFunc(url, unicode.IsControl) {
		return label
	}
	const osc8, st = "\x1b]8;;", "\x1b\\"
	return osc8 + url + st + label + osc8 + st
}

// profileWriter rewrites b for profile before writing it to w and reports the
// count in terms of the caller's bytes. colorprofile.Writer reports the length
// of the rewritten output, which io.Copy and friends would treat as a short
// write whenever escapes were stripped or downsampled.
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
