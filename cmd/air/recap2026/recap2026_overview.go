package recap2026

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"github.com/databricks/cli/libs/imageio"
	xdraw "golang.org/x/image/draw"
)

const (
	recapOverviewName = "00-overview.png"
	overviewCardSize  = 540
	overviewGutter    = 24
	overviewColumns   = 3
)

// renderRecapOverview keeps the overview in memory, alongside the individual cards.
func renderRecapOverview(cards []recapCardImage) (recapCardImage, error) {
	columns := min(overviewColumns, len(cards))
	rows := (len(cards) + columns - 1) / columns
	width := columns*overviewCardSize + (columns+1)*overviewGutter
	height := rows*overviewCardSize + (rows+1)*overviewGutter
	overview := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(overview, overview.Bounds(), image.NewUniform(color.RGBA{R: 24, G: 24, B: 24, A: 255}), image.Point{}, draw.Src)
	for i, card := range cards {
		im, err := png.Decode(bytes.NewReader(card.png))
		if err != nil {
			return recapCardImage{}, fmt.Errorf("failed to build overview from %s: %w", card.name, err)
		}
		x := overviewGutter + (i%columns)*(overviewCardSize+overviewGutter)
		y := overviewGutter + (i/columns)*(overviewCardSize+overviewGutter)
		xdraw.CatmullRom.Scale(overview, image.Rect(x, y, x+overviewCardSize, y+overviewCardSize), im, im.Bounds(), draw.Src, nil)
	}
	data, err := imageio.EncodePNG(overview)
	if err != nil {
		return recapCardImage{}, fmt.Errorf("failed to encode recap overview: %w", err)
	}
	return recapCardImage{name: recapOverviewName, png: data}, nil
}
