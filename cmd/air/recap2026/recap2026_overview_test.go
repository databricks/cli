package recap2026

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"
	"testing"

	"github.com/databricks/cli/libs/imageio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecapOverviewGrid(t *testing.T) {
	for _, n := range []int{1, 3, 4, 7} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			var cards []recapCardImage
			var colors []color.RGBA
			for i := range n {
				col := color.RGBA{R: uint8(25 * (i + 1)), G: 100, B: 200, A: 255}
				im := image.NewRGBA(image.Rect(0, 0, cardSize, cardSize))
				draw.Draw(im, im.Bounds(), image.NewUniform(col), image.Point{}, draw.Src)
				data, err := imageio.EncodePNG(im)
				require.NoError(t, err)
				cards = append(cards, recapCardImage{name: strconv.Itoa(i), png: data})
				colors = append(colors, col)
			}
			got, err := renderRecapOverview(cards)
			require.NoError(t, err)
			assert.Equal(t, "00-overview.png", got.name)
			im, err := png.Decode(bytes.NewReader(got.png))
			require.NoError(t, err)
			columns := min(3, n)
			rows := (n + columns - 1) / columns
			assert.Equal(t, image.Rect(0, 0, columns*540+(columns+1)*24, rows*540+(rows+1)*24), im.Bounds())
			background := color.RGBAModel.Convert(im.At(0, 0))
			for i, col := range colors {
				x := 24 + (i%columns)*564 + 270
				y := 24 + (i/columns)*564 + 270
				assert.Equal(t, col, color.RGBAModel.Convert(im.At(x, y)), "card %d", i)
				assert.Equal(t, background, color.RGBAModel.Convert(im.At(x, y-271)), "gutter above card %d", i)
			}
			if n%columns != 0 {
				assert.Equal(t, background, color.RGBAModel.Convert(im.At(im.Bounds().Max.X-25, im.Bounds().Max.Y-25)))
			}
		})
	}
}
