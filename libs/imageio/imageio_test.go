package imageio

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
)

func TestEncodePNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	want := color.RGBA{R: 50, G: 100, B: 200, A: 255}
	img.SetRGBA(1, 2, want)

	data, err := EncodePNG(img)
	require.NoError(t, err)
	got, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	assert.Equal(t, img.Bounds(), got.Bounds())
	assert.Equal(t, want, color.RGBAModel.Convert(got.At(1, 2)))
}

func TestEncodePNGRejectsEmptyImage(t *testing.T) {
	data, err := EncodePNG(image.NewRGBA(image.Rectangle{}))
	require.Error(t, err)
	assert.Nil(t, data)
}

func TestWrapWords(t *testing.T) {
	f, err := opentype.Parse(goregular.TTF)
	require.NoError(t, err)
	face, err := NewFace(f, 20)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, face.Close()) })
	width := font.MeasureString(face, "hello world").Ceil()

	tests := []struct {
		name  string
		text  string
		lines []string
		fits  bool
	}{
		{
			name:  "wraps at a word boundary",
			text:  "hello world hello",
			lines: []string{"hello world", "hello"},
			fits:  true,
		},
		{
			name:  "normalizes whitespace",
			text:  "  hello\tworld\n",
			lines: []string{"hello world"},
			fits:  true,
		},
		{
			name:  "reports a word that cannot fit",
			text:  strings.Repeat("wide", 10),
			lines: []string{strings.Repeat("wide", 10)},
		},
		{
			name: "empty text",
			fits: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lines, fits := WrapWords(face, tc.text, width)
			assert.Equal(t, tc.lines, lines)
			assert.Equal(t, tc.fits, fits)
		})
	}
}

func TestEllipsize(t *testing.T) {
	f, err := opentype.Parse(goregular.TTF)
	require.NoError(t, err)
	face, err := NewFace(f, 20)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, face.Close()) })
	width := font.MeasureString(face, "hello…").Ceil()

	got := Ellipsize(face, "hello world", width)
	assert.Equal(t, "hello…", got)
	assert.LessOrEqual(t, font.MeasureString(face, got).Ceil(), width)
}
