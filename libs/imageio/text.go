package imageio

import (
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

func NewFace(f *opentype.Font, size float64) (font.Face, error) {
	return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
}

// WrapWords greedily wraps text to maxWidth. ok is false when a line is still
// too wide, which happens when a single word is wider than maxWidth.
func WrapWords(face font.Face, text string, maxWidth int) (lines []string, ok bool) {
	var line string
	for word := range strings.FieldsSeq(text) {
		if line == "" {
			line = word
			continue
		}
		if candidate := line + " " + word; font.MeasureString(face, candidate).Ceil() <= maxWidth {
			line = candidate
			continue
		}
		lines = append(lines, line)
		line = word
	}
	if line != "" {
		lines = append(lines, line)
	}
	for _, l := range lines {
		if font.MeasureString(face, l).Ceil() > maxWidth {
			return lines, false
		}
	}
	return lines, true
}

// Ellipsize appends "…" to s, dropping trailing runes until the result fits.
func Ellipsize(face font.Face, s string, maxWidth int) string {
	r := []rune(s)
	for len(r) > 0 && font.MeasureString(face, string(r)+"…").Ceil() > maxWidth {
		r = r[:len(r)-1]
	}
	return strings.TrimRight(string(r), " ") + "…"
}
