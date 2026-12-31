package recap2026

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"sync"
	"unicode"

	"github.com/databricks/cli/libs/imageio"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Card geometry, in pixels. 1080x1080 is a square both X and LinkedIn display
// without cropping.
const (
	cardSize     = 1080
	cardMargin   = 96
	cardContentW = cardSize - 2*cardMargin
	cardHeaderY  = 118 // header baseline
	cardFooterY  = 1000
	cardTop      = 200 // first content line
	cardBottom   = 925 // last content line
	cardGap      = 28
	cardSizeStep = 4
)

const recapHashtag = "#DatabricksAIRuntime"

// Poppins (SIL OFL 1.1, see assets/fonts/OFL.txt and NOTICE): Black for display
// text, SemiBold for body text. Two weights keep the binary small.
var (
	//go:embed assets/fonts/Poppins-Black.ttf
	poppinsBlackTTF []byte
	//go:embed assets/fonts/Poppins-SemiBold.ttf
	poppinsSemiBoldTTF []byte
)

type recapFonts struct {
	display, body *opentype.Font
}

var loadRecapFonts = sync.OnceValues(func() (recapFonts, error) {
	var fonts recapFonts
	var err error
	if fonts.display, err = opentype.Parse(poppinsBlackTTF); err != nil {
		return fonts, fmt.Errorf("failed to parse display font: %w", err)
	}
	if fonts.body, err = opentype.Parse(poppinsSemiBoldTTF); err != nil {
		return fonts, fmt.Errorf("failed to parse body font: %w", err)
	}
	return fonts, nil
})

// The card palette.
var (
	colInk       = rgb(0x1B1035)
	colCream     = rgb(0xFFF4E2)
	colLime      = rgb(0xC6F432)
	colPink      = rgb(0xFF4FA3)
	colCobalt    = rgb(0x2A4BEB)
	colTangerine = rgb(0xFF7A1F)
	colViolet    = rgb(0x7B3CF2)
	colSun       = rgb(0xFFD23C)
	colMint      = rgb(0x3DE3B6)
	colSky       = rgb(0x7FCBFF)

	colIndigo     = rgb(0x584997)
	colDeepIndigo = rgb(0x301166)
	colPaleMint   = rgb(0xC6F4EB)
)

func rgb(hex uint32) color.RGBA {
	return color.RGBA{R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex), A: 0xff}
}

// cardStyle is a card's background and the colors drawn on it.
type cardStyle struct {
	base     color.RGBA
	spots    []colorSpot
	text     color.RGBA
	command  color.RGBA // command footer text
	pop      color.RGBA // hero-number shadow
	pill     color.RGBA // label pill fill; pill text is pillText
	pillText color.RGBA
	art      artColors
}

// cardStyles gives each card its own palette, so the deck alternates light and
// dark, flat and mesh backgrounds.
var cardStyles = map[cardKind]cardStyle{
	cardTitle: {
		base: colCream,
		spots: []colorSpot{
			{at: pt{0, 0}, radius: 620, col: colPink, strength: 0.5},
			{at: pt{1080, 160}, radius: 520, col: colSky, strength: 0.55},
			{at: pt{1000, 1080}, radius: 600, col: colSun, strength: 0.6},
		},
		text: colInk, command: colIndigo, pop: colPink, pill: colCobalt, pillText: colCream,
		art: artColors{primary: colPink, secondary: colSun, tertiary: colCobalt, highlight: colCream},
	},
	cardRuns: {
		base: colLime,
		spots: []colorSpot{
			{at: pt{0, 1080}, radius: 560, col: colMint, strength: 0.55},
			{at: pt{1080, 0}, radius: 460, col: colSun, strength: 0.5},
		},
		text: colInk, command: colIndigo, pop: colPink, pill: colInk, pillText: colLime,
		art: artColors{primary: colCream, secondary: colPink, tertiary: colSky, highlight: colSun},
	},
	cardGPUHours: {
		base: colCobalt,
		spots: []colorSpot{
			{at: pt{0, 1080}, radius: 700, col: colViolet, strength: 0.75},
			{at: pt{1080, 0}, radius: 480, col: rgb(0x4F8BFF), strength: 0.6},
		},
		text: colCream, command: colPaleMint, pop: colInk, pill: colSun, pillText: colInk,
		art: artColors{primary: colCream, secondary: colPink, tertiary: colSun, highlight: colInk},
	},
	cardFavoriteGPU: {
		base: colPink,
		spots: []colorSpot{
			{at: pt{1080, 1080}, radius: 700, col: colTangerine, strength: 0.7},
			{at: pt{0, 0}, radius: 460, col: rgb(0xFF8AC4), strength: 0.6},
		},
		text: colInk, command: colDeepIndigo, pop: colCream, pill: colInk, pillText: colCream,
		art: artColors{primary: colCream, secondary: colCobalt, tertiary: colSun, highlight: colInk},
	},
	cardLongestRun: {
		base: colTangerine,
		spots: []colorSpot{
			{at: pt{0, 0}, radius: 600, col: colSun, strength: 0.55},
			{at: pt{1080, 1080}, radius: 560, col: colPink, strength: 0.45},
		},
		text: colInk, command: colDeepIndigo, pop: colCream, pill: colInk, pillText: colSun,
		art: artColors{primary: colCream, secondary: colInk, tertiary: colPink, highlight: colSky},
	},
	cardPeakGPUs: {
		base: colViolet,
		spots: []colorSpot{
			{at: pt{880, 300}, radius: 560, col: colPink, strength: 0.45},
			{at: pt{0, 1080}, radius: 700, col: colCobalt, strength: 0.6},
		},
		text: colCream, command: colPaleMint, pop: colInk, pill: colSun, pillText: colInk,
		art: artColors{primary: colCream, secondary: colPink, tertiary: colMint, highlight: colSun},
	},
	cardPersona: {
		base: colViolet,
		spots: []colorSpot{
			{at: pt{0, 1080}, radius: 760, col: colCobalt, strength: 0.75},
			{at: pt{1080, 0}, radius: 600, col: colPink, strength: 0.55},
		},
		text: colCream, command: colPaleMint, pop: colInk, pill: colInk, pillText: colSun,
		art: artColors{primary: colCobalt, secondary: colPink, tertiary: colMint, highlight: colCream},
	},
}

// confettiColors is shared by every card that throws confetti.
var confettiColors = []color.RGBA{colSun, colPink, colMint, colSky, colTangerine, colCream, colLime}

// textStyle bounds how a text block may be sized: the largest size whose
// word-wrapped lines all fit width within maxLines wins.
type textStyle struct {
	font        *opentype.Font
	maxSize     float64
	minSize     float64
	maxLines    int
	lineSpacing float64 // line advance as a multiple of the font size
	width       int
}

// textBlock is a laid-out block of text ready to draw.
type textBlock struct {
	face    font.Face
	lines   []string
	advance int
	cap     int // cap height: from the block top to the first baseline
	descent int
}

func (b textBlock) height() int {
	if len(b.lines) == 0 {
		return 0
	}
	return b.cap + (len(b.lines)-1)*b.advance + b.descent
}

func (b textBlock) width() int {
	w := 0
	for _, l := range b.lines {
		w = max(w, font.MeasureString(b.face, l).Ceil())
	}
	return w
}

// layoutText picks the largest size in [minSize, maxSize] at which text wraps
// into at most maxLines lines of st.width. Text that doesn't fit even at
// minSize is cut to maxLines and ellipsized, so the block's size is bounded.
func layoutText(text string, st textStyle) (textBlock, error) {
	for size := st.maxSize; ; size -= cardSizeStep {
		size = max(size, st.minSize)
		face, err := imageio.NewFace(st.font, size)
		if err != nil {
			return textBlock{}, fmt.Errorf("failed to create font face: %w", err)
		}
		lines, ok := imageio.WrapWords(face, text, st.width)
		if len(lines) == 0 {
			_ = face.Close()
			return textBlock{}, nil
		}
		fits := ok && len(lines) <= st.maxLines
		if fits || size == st.minSize {
			if !fits {
				lines = clampLines(face, lines, st.maxLines, st.width)
			}
			return textBlock{
				face:    face,
				lines:   lines,
				advance: int(size * st.lineSpacing),
				cap:     face.Metrics().CapHeight.Ceil(),
				descent: inkDescent(face, lines[len(lines)-1]),
			}, nil
		}
		_ = face.Close()
	}
}

// inkDescent is how far the line's glyphs reach below the baseline, so digits
// without descenders don't reserve empty space under a hero number.
func inkDescent(face font.Face, line string) int {
	b, _ := font.BoundString(face, line)
	return max(b.Max.Y.Ceil(), 0)
}

// clampLines keeps at most maxLines lines and ellipsizes any line that is too
// wide, plus the last kept line when lines were dropped.
func clampLines(face font.Face, lines []string, maxLines, maxWidth int) []string {
	dropped := len(lines) > maxLines
	lines = lines[:min(len(lines), maxLines)]
	for i, l := range lines {
		if font.MeasureString(face, l).Ceil() > maxWidth || (dropped && i == len(lines)-1) {
			lines[i] = imageio.Ellipsize(face, l, maxWidth)
		}
	}
	return lines
}

// textRun records how well one drawn line of text stands out from what was
// behind it: the 5th-percentile and median WCAG contrast over its glyph pixels.
type textRun struct {
	text       string
	p5, median float64
	// box is the text's unclipped glyph bounds on the canvas it was drawn on;
	// layered is set once that canvas was composited onto the card as a layer.
	box     image.Rectangle
	layered bool
}

// drawText draws s with its baseline at (x, y). Only text meant to be read is
// recorded; shadow and outline copies pass record=false.
func (c *canvas) drawText(face font.Face, col color.RGBA, x, y int, s string, record bool) {
	b, _ := font.BoundString(face, s)
	box := image.Rect(x+b.Min.X.Floor(), y+b.Min.Y.Floor(), x+b.Max.X.Ceil(), y+b.Max.Y.Ceil())
	r := box.Intersect(c.img.Bounds())
	if r.Empty() {
		return
	}
	mask := image.NewAlpha(r)
	d := font.Drawer{Dst: mask, Src: image.Opaque, Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
	if record {
		c.recordContrast(s, col, mask, box)
	}
	draw.DrawMask(c.img, r, image.NewUniform(col), image.Point{}, mask, r.Min, draw.Over)
}

func (c *canvas) recordContrast(s string, col color.RGBA, mask *image.Alpha, box image.Rectangle) {
	fg := relativeLuminance(col)
	var ratios []float64
	b := mask.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			if mask.AlphaAt(x, y).A < 0xc0 {
				continue
			}
			ratios = append(ratios, contrastRatio(fg, relativeLuminance(c.img.RGBAAt(x, y))))
		}
	}
	if len(ratios) == 0 {
		return
	}
	slices.Sort(ratios)
	c.texts = append(c.texts, textRun{text: s, p5: ratios[len(ratios)/20], median: ratios[len(ratios)/2], box: box})
}

// relativeLuminance is the WCAG 2 relative luminance of an opaque color.
// See https://www.w3.org/TR/WCAG21/#dfn-relative-luminance.
func relativeLuminance(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func contrastRatio(l1, l2 float64) float64 {
	return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
}

// textEffect adds a hard drop shadow and/or an outline behind text.
type textEffect struct {
	shadow    color.RGBA
	shadowOff pt
	outline   color.RGBA
	outlineW  float64
}

const outlineSteps = 16

// alignment places each line of a block within its width.
type alignment int

const (
	alignLeft alignment = iota
	alignCenter
)

// drawBlock draws b with its top-left at (x, top) inside a box of width w and
// returns the box the text occupies.
func (c *canvas) drawBlock(b textBlock, x, top, w int, align alignment, col color.RGBA, fx textEffect) image.Rectangle {
	for i, line := range b.lines {
		lx := x
		if align == alignCenter {
			lx = x + (w-font.MeasureString(b.face, line).Ceil())/2
		}
		y := top + b.cap + i*b.advance
		if fx.shadow.A > 0 {
			sx, sy := lx+int(fx.shadowOff.x), y+int(fx.shadowOff.y)
			c.drawOutlineCopies(b.face, fx.shadow, sx, sy, line, fx.outlineW)
			c.drawText(b.face, fx.shadow, sx, sy, line, false)
		}
		if fx.outline.A > 0 {
			c.drawOutlineCopies(b.face, fx.outline, lx, y, line, fx.outlineW)
		}
		c.drawText(b.face, col, lx, y, line, true)
	}
	return image.Rect(x, top, x+w, top+b.height())
}

// drawOutlineCopies fakes a stroked outline by stamping the text around a circle.
func (c *canvas) drawOutlineCopies(face font.Face, col color.RGBA, x, y int, s string, r float64) {
	if r <= 0 {
		return
	}
	for i := range outlineSteps {
		a := 2 * math.Pi * float64(i) / outlineSteps
		c.drawText(face, col, x+int(math.Round(r*math.Cos(a))), y+int(math.Round(r*math.Sin(a))), s, false)
	}
}

// stickerLayer draws b on a rounded sticker (fill, ink outline, hard shadow) on
// its own layer, ready to be rotated onto the card with drawLayer.
func stickerLayer(b textBlock, padX, padY int, fill, textCol, shadow color.RGBA, outlineW float64, shadowOff pt) *canvas {
	w, h := b.width()+2*padX, b.height()+2*padY
	margin := int(outlineW) + int(max(shadowOff.x, shadowOff.y)) + 4
	layer := newCanvas(w+2*margin, h+2*margin)
	m := float64(margin)
	radius := min(float64(h)/2, 48)
	layer.sticker(roundRect(m, m, m+float64(w), m+float64(h), radius), stickerStyle{
		fill: fill, outline: colInk, shadow: shadow, outlineW: outlineW, shadowOff: shadowOff,
	})
	layer.drawBlock(b, margin+padX, margin+padY, b.width(), alignCenter, textCol, textEffect{})
	return layer
}

// layerBox is the axis-aligned box a layer covers when centered on at, before
// rotation; used to keep confetti off it.
func layerBox(layer *canvas, at pt) image.Rectangle {
	b := layer.img.Bounds()
	return image.Rect(int(at.x)-b.Dx()/2, int(at.y)-b.Dy()/2, int(at.x)+b.Dx()/2, int(at.y)+b.Dy()/2)
}

// cardBuilder holds the state shared while one card is laid out.
type cardBuilder struct {
	c     *canvas
	fonts recapFonts
	style cardStyle
	card  recapCard
	avoid []image.Rectangle
}

func (cb *cardBuilder) layout(text string, st textStyle) (textBlock, error) {
	return layoutText(text, st)
}

func (cb *cardBuilder) display(maxSize, minSize float64, maxLines, width int) textStyle {
	return textStyle{font: cb.fonts.display, maxSize: maxSize, minSize: minSize, maxLines: maxLines, lineSpacing: 0.92, width: width}
}

// label is display text set small, which needs looser leading than a hero.
func (cb *cardBuilder) label(maxSize, minSize float64, maxLines, width int) textStyle {
	st := cb.display(maxSize, minSize, maxLines, width)
	st.lineSpacing = 1.12
	return st
}

func (cb *cardBuilder) body(maxSize, minSize float64, maxLines, width int) textStyle {
	return textStyle{font: cb.fonts.body, maxSize: maxSize, minSize: minSize, maxLines: maxLines, lineSpacing: 1.3, width: width}
}

// hero draws the big stat in the card's text color with a hard pop shadow.
func (cb *cardBuilder) hero(b textBlock, x, top, w int, align alignment) image.Rectangle {
	off := math.Max(8, float64(b.cap)/14)
	r := cb.c.drawBlock(b, x, top, w, align, cb.style.text, textEffect{shadow: cb.style.pop, shadowOff: pt{off, off}})
	cb.avoid = append(cb.avoid, r.Inset(-12))
	return r
}

// plain draws body text in the card's text color.
func (cb *cardBuilder) plain(b textBlock, x, top, w int, align alignment) image.Rectangle {
	r := cb.c.drawBlock(b, x, top, w, align, cb.style.text, textEffect{})
	cb.avoid = append(cb.avoid, r.Inset(-12))
	return r
}

// pill draws b on a flat pill sticker with its top-left at (x, top), or
// centered in width w for alignCenter, and returns the pill's box.
func (cb *cardBuilder) pill(b textBlock, x, top, w int, align alignment) image.Rectangle {
	layer := stickerLayer(b, 30, 18, cb.style.pill, cb.style.pillText, colInk, 5, pt{7, 7})
	lw, lh := layer.img.Bounds().Dx(), layer.img.Bounds().Dy()
	if align == alignCenter {
		x += (w - lw) / 2
	}
	at := pt{float64(x + lw/2), float64(top + lh/2)}
	cb.c.drawLayer(layer, at, 0)
	r := layerBox(layer, at)
	cb.avoid = append(cb.avoid, r)
	return r
}

// pillHeight is the box height pill() will use for b.
func pillHeight(b textBlock) int {
	return b.height() + 2*18 + 2*(5+7+4)
}

// renderRecapCard draws one card; page is 1-based.
func renderRecapCard(card recapCard, page, total int) (*canvas, error) {
	fonts, err := loadRecapFonts()
	if err != nil {
		return nil, err
	}
	if card.kind == cardTitle && !fontSupportsText(fonts.body, card.kicker) {
		card.kicker = "Hey, here's your"
	}
	if card.kind == cardLongestRun && !fontSupportsText(fonts.display, card.label) {
		card.label = card.hardwareLabel
	}
	cb := &cardBuilder{c: newCanvas(cardSize, cardSize), fonts: fonts, style: cardStyles[card.kind], card: card}
	cb.avoid = []image.Rectangle{image.Rect(0, 0, cardSize, 160), image.Rect(0, 950, cardSize, cardSize)}
	cb.c.paintBackground(cb.style.base, cb.style.spots)

	switch card.kind {
	case cardTitle:
		err = cb.drawTitle()
	case cardRuns:
		err = cb.drawRuns()
	case cardGPUHours:
		err = cb.drawGPUHours()
	case cardFavoriteGPU:
		err = cb.drawFavoriteGPU()
	case cardLongestRun:
		err = cb.drawLongestRun()
	case cardPeakGPUs:
		err = cb.drawPeakGPUs()
	case cardPersona:
		err = cb.drawPersona()
	}
	if err != nil {
		return nil, err
	}
	if err := cb.drawChrome(page, total); err != nil {
		return nil, err
	}
	return cb.c, nil
}

// fontSupportsText prevents missing-glyph boxes in user-supplied card labels.
func fontSupportsText(f *opentype.Font, text string) bool {
	for _, r := range text {
		if unicode.IsSpace(r) {
			continue
		}
		index, err := f.GlyphIndex(nil, r)
		if err != nil || index == 0 {
			return false
		}
	}
	return true
}

// drawChrome draws the header, the page sticker, and the footer.
func (cb *cardBuilder) drawChrome(page, total int) error {
	header, err := imageio.NewFace(cb.fonts.display, 30)
	if err != nil {
		return err
	}
	defer header.Close()
	cb.drawTracked(header, cardMargin, cardHeaderY, cb.card.header, 3)

	pageText := fmt.Sprintf("%d / %d", page, total)
	b, err := layoutText(pageText, cb.display(30, 30, 1, 400))
	if err != nil {
		return err
	}
	fill := colCream
	if cb.style.base == colCream {
		fill = colSun
	}
	layer := stickerLayer(b, 22, 12, fill, colInk, colInk, 4, pt{6, 6})
	lw := layer.img.Bounds().Dx()
	cb.c.drawLayer(layer, pt{float64(cardSize - cardMargin - lw/2 + 10), float64(cardHeaderY - 12)}, 0)

	spark := starburst(pt{cardMargin + 12, cardFooterY - 10}, 15, 5, 4, 0)
	cb.c.stroke(colInk, 6, true, spark)
	cb.c.fill(colSun, spark)
	tag, err := imageio.NewFace(cb.fonts.display, 28)
	if err != nil {
		return err
	}
	defer tag.Close()
	tagW := font.MeasureString(tag, recapHashtag).Ceil()
	cb.c.drawText(tag, cb.style.text, cardSize-cardMargin-tagW, cardFooterY, recapHashtag, true)

	command, err := imageio.NewFace(cb.fonts.body, 22)
	if err != nil {
		return err
	}
	defer command.Close()
	// Align the glyphs' center, rather than their baseline, with the star.
	bounds, _ := font.BoundString(command, recap2026Command)
	commandY := cardFooterY - 10 - (bounds.Min.Y.Floor()+bounds.Max.Y.Ceil())/2
	cb.c.drawText(command, cb.style.command, cardMargin+38, commandY, recap2026Command, true)
	return nil
}

// drawTracked draws s with extra letter spacing, for the small-caps header.
func (cb *cardBuilder) drawTracked(face font.Face, x, y int, s string, tracking int) {
	for _, r := range s {
		g := string(r)
		cb.c.drawText(face, cb.style.text, x, y, g, true)
		x += font.MeasureString(face, g).Ceil() + tracking
	}
}

// stackBottom returns the top y at which a stack of the given heights, with
// cardGap between them, ends exactly at bottom.
func stackBottom(bottom int, heights ...int) int {
	total := cardGap * (len(heights) - 1)
	for _, h := range heights {
		total += h
	}
	return bottom - total
}

func (cb *cardBuilder) drawTitle() error {
	st := cb.style
	kicker, err := cb.layout(cb.card.kicker, cb.body(50, 34, 2, cardContentW))
	if err != nil {
		return err
	}
	cb.plain(kicker, cardMargin, cardTop, cardContentW, alignLeft)

	// The year: cream with an ink outline and a chunky colored shadow, tilted.
	year, err := cb.layout(cb.card.value, cb.display(330, 160, 1, 760))
	if err != nil {
		return err
	}
	const pad, shadow = 40, 18
	yearLayer := newCanvas(year.width()+2*pad+shadow, year.height()+2*pad+shadow)
	yearLayer.drawBlock(year, pad, pad, year.width(), alignLeft, colCream, textEffect{
		shadow: st.art.tertiary, shadowOff: pt{shadow, shadow}, outline: colInk, outlineW: 10,
	})
	yearAt := pt{float64(cardMargin - pad + yearLayer.img.Bounds().Dx()/2 + 10), 505}

	recap, err := cb.layout(cb.card.label, cb.display(72, 48, 1, 600))
	if err != nil {
		return err
	}
	pillLayer := stickerLayer(recap, 36, 20, st.pill, st.pillText, colInk, 6, pt{9, 9})
	pillAt := pt{float64(cardMargin + pillLayer.img.Bounds().Dx()/2 + 40), 730}

	subline, err := cb.layout(cb.card.subline, cb.body(38, 30, 2, 560))
	if err != nil {
		return err
	}
	subTop := cardBottom - subline.height()

	giftAt, giftSize := pt{850, 745}, 300.0
	cb.avoid = append(cb.avoid,
		layerBox(yearLayer, yearAt), layerBox(pillLayer, pillAt),
		image.Rect(cardMargin, subTop, cardMargin+560, cardBottom).Inset(-12),
		squareBox(giftAt, giftSize))

	cb.c.confetti(11, 140, confettiColors, colInk, cb.avoid)
	cb.c.drawArt(giftArt(st.art), giftAt, giftSize, 8, colInk, colInk)
	cb.c.drawLayer(yearLayer, yearAt, -6)
	cb.c.drawLayer(pillLayer, pillAt, 4)
	cb.plain(subline, cardMargin, subTop, 560, alignLeft)
	return nil
}

// squareBox is the box of an illustration of the given size centered on at.
func squareBox(at pt, size float64) image.Rectangle {
	h := int(size / 2)
	return image.Rect(int(at.x)-h, int(at.y)-h, int(at.x)+h, int(at.y)+h)
}

func (cb *cardBuilder) drawRuns() error {
	st := cb.style
	value, err := cb.layout(cb.card.value, cb.display(270, 120, 1, cardContentW))
	if err != nil {
		return err
	}
	label, err := cb.layout(cb.card.label, cb.display(46, 34, 1, cardContentW-60))
	if err != nil {
		return err
	}
	subline, err := cb.layout(cb.card.subline, cb.body(38, 30, 2, cardContentW))
	if err != nil {
		return err
	}
	top := stackBottom(cardBottom, value.height(), pillHeight(label), subline.height())

	// A cobalt blob with the rocket blasting off across it.
	artAt := pt{790, 330}
	cb.c.sticker(blob(artAt, 190, 7), stickerStyle{fill: colCobalt, outline: colInk, shadow: colInk, outlineW: 6, shadowOff: pt{12, 12}})
	cb.c.drawArt(rocketArt(st.art), artAt, 360, 32, colInk, colInk)
	cb.avoid = append(cb.avoid, image.Rect(0, top-20, cardSize, cardBottom))
	cb.sparkles(artAt, 255, 3)

	y := top
	cb.hero(value, cardMargin, y, cardContentW, alignLeft)
	y += value.height() + cardGap
	cb.pill(label, cardMargin, y, cardContentW, alignLeft)
	y += pillHeight(label) + cardGap
	cb.plain(subline, cardMargin, y, cardContentW, alignLeft)
	return nil
}

// sparkles scatters a few four-point stars on a ring around at.
func (cb *cardBuilder) sparkles(at pt, radius float64, seed uint32) {
	for i := range uint32(5) {
		a := hashUnit(seed, i)*2*math.Pi + float64(i)
		size := 16 + hashUnit(seed, i+10)*16
		s := starburst(pt{at.x + radius*math.Cos(a), at.y + radius*math.Sin(a)}, size, size*0.35, 4, 0)
		if overlapsAny(s.bounds(), cb.avoid) {
			continue
		}
		cb.c.stroke(colInk, 6, true, s)
		cb.c.fill(colSun, s)
	}
}

func (cb *cardBuilder) drawGPUHours() error {
	st := cb.style
	value, err := cb.layout(cb.card.value, cb.display(250, 120, 1, cardContentW))
	if err != nil {
		return err
	}
	label, err := cb.layout(cb.card.label, cb.display(52, 36, 1, cardContentW-60))
	if err != nil {
		return err
	}
	const subW = 470
	subline, err := cb.layout(cb.card.subline, cb.body(38, 30, 3, subW))
	if err != nil {
		return err
	}

	y := cardTop + 10
	cb.hero(value, cardMargin, y, cardContentW, alignLeft)
	y += value.height() + cardGap
	cb.pill(label, cardMargin, y, cardContentW, alignLeft)
	cb.plain(subline, cardMargin, cardBottom-subline.height(), subW, alignLeft)

	artAt := pt{785, 705}
	burst := starburst(artAt, 230, 195, 22, 0)
	cb.c.sticker(burst, stickerStyle{fill: colSun, outline: colInk, shadow: colInk, outlineW: 5, shadowOff: pt{10, 10}})
	cb.c.drawArt(chipArt(st.art), artAt, 300, -12, colInk, colInk)
	return nil
}

func (cb *cardBuilder) drawFavoriteGPU() error {
	st := cb.style
	kicker, err := cb.layout(cb.card.kicker, cb.display(58, 40, 1, cardContentW))
	if err != nil {
		return err
	}
	cb.plain(kicker, cardMargin, cardTop, cardContentW, alignCenter)

	value, err := cb.layout(cb.card.value, cb.display(220, 100, 1, 640))
	if err != nil {
		return err
	}
	sticker := stickerLayer(value, 56, 34, colSun, colInk, colInk, 8, pt{16, 16})
	stickerAt := pt{540, float64(cardTop + kicker.height() + 60 + sticker.img.Bounds().Dy()/2)}
	stickerBox := layerBox(sticker, stickerAt)

	label, err := cb.layout(cb.card.label, cb.display(46, 34, 1, cardContentW-60))
	if err != nil {
		return err
	}
	subline, err := cb.layout(cb.card.subline, cb.body(38, 30, 2, cardContentW))
	if err != nil {
		return err
	}
	cb.avoid = append(cb.avoid, stickerBox)

	labelTop := stickerBox.Max.Y + 34
	subTop := labelTop + pillHeight(label) + cardGap
	chipAt := pt{900, float64(stickerBox.Min.Y) + 10}
	cb.avoid = append(cb.avoid, squareBox(chipAt, 220),
		image.Rect(cardMargin, labelTop, cardSize-cardMargin, subTop+subline.height()).Inset(-12))
	cb.c.confetti(5, 40, confettiColors, colInk, cb.avoid)

	cb.c.drawArt(chipArt(st.art), chipAt, 190, 18, colInk, colInk)
	cb.c.drawLayer(sticker, stickerAt, -5)
	cb.pill(label, cardMargin, labelTop, cardContentW, alignCenter)
	cb.plain(subline, cardMargin, subTop, cardContentW, alignCenter)
	return nil
}

func (cb *cardBuilder) drawLongestRun() error {
	st := cb.style
	const colW = 500
	kicker, err := cb.layout(cb.card.kicker, cb.body(46, 34, 1, colW))
	if err != nil {
		return err
	}
	value, err := cb.layout(cb.card.value, cb.display(240, 110, 2, colW))
	if err != nil {
		return err
	}
	label, err := cb.layout(cb.card.label, cb.label(44, 32, 2, cardContentW))
	if err != nil {
		return err
	}
	subline, err := cb.layout(cb.card.subline, cb.body(36, 28, 2, cardContentW))
	if err != nil {
		return err
	}

	artAt := pt{820, 470}
	cb.c.fill(withAlpha(colCream, 0x50), blob(pt{artAt.x - 10, artAt.y + 20}, 250, 3))
	cb.c.drawArt(stopwatchArt(st.art), artAt, 400, 12, colInk, colInk)

	y := cardTop
	cb.plain(kicker, cardMargin, y, colW, alignLeft)
	y += kicker.height() + cardGap
	cb.hero(value, cardMargin, y, colW, alignLeft)
	bottomTop := stackBottom(cardBottom, label.height(), subline.height())
	cb.plain(label, cardMargin, bottomTop, cardContentW, alignLeft)
	cb.plain(subline, cardMargin, bottomTop+label.height()+cardGap, cardContentW, alignLeft)
	return nil
}

func (cb *cardBuilder) drawPeakGPUs() error {
	st := cb.style
	value, err := cb.layout(cb.card.value, cb.display(220, 110, 1, cardContentW))
	if err != nil {
		return err
	}
	label, err := cb.layout(cb.card.label, cb.display(44, 32, 1, cardContentW-60))
	if err != nil {
		return err
	}
	subline, err := cb.layout(cb.card.subline, cb.body(36, 28, 2, 820))
	if err != nil {
		return err
	}
	top := stackBottom(cardBottom, value.height(), pillHeight(label), subline.height())

	artAt := pt{540, float64(cardTop+top)/2 - 15}
	radius := float64(top-cardTop)/2 - 10
	burst := starburst(artAt, radius, radius*0.84, 18, 5)
	cb.c.sticker(burst, stickerStyle{fill: colSun, outline: colInk, shadow: colInk, outlineW: 5, shadowOff: pt{10, 10}})
	cb.c.drawArt(chipStackArt(st.art), artAt, radius*1.45, -8, colInk, colInk)

	y := top
	cb.hero(value, cardMargin, y, cardContentW, alignCenter)
	y += value.height() + cardGap
	cb.pill(label, cardMargin, y, cardContentW, alignCenter)
	y += pillHeight(label) + cardGap
	cb.plain(subline, (cardSize-820)/2, y, 820, alignCenter)
	return nil
}

func (cb *cardBuilder) drawPersona() error {
	st := cb.style
	kicker, err := cb.layout(cb.card.kicker, cb.display(44, 32, 1, 600))
	if err != nil {
		return err
	}
	title, err := cb.layout(cb.card.value, cb.display(150, 80, 2, 720))
	if err != nil {
		return err
	}
	tagline, err := cb.layout(cb.card.subline, cb.body(38, 30, 3, cardContentW))
	if err != nil {
		return err
	}
	tagTop := cardBottom - tagline.height()

	badge := stickerLayer(title, 50, 36, colCream, colInk, colPink, 8, pt{18, 18})
	badgeH := badge.img.Bounds().Dy()
	badgeW := badge.img.Bounds().Dx()
	badgeAt := pt{float64(cardMargin - 20 + badgeW/2), float64(tagTop - 40 - badgeH/2)}
	kickerTop := int(badgeAt.y) - badgeH/2 - pillHeight(kicker) + 10

	artAt := pt{815, 300}
	cb.avoid = append(cb.avoid, layerBox(badge, badgeAt), squareBox(artAt, 360),
		image.Rect(cardMargin, tagTop, cardMargin+cardContentW, cardBottom).Inset(-12),
		image.Rect(cardMargin, kickerTop, cardMargin+600, kickerTop+pillHeight(kicker)))
	cb.c.confetti(23, 160, confettiColors, colInk, cb.avoid)

	burst := starburst(artAt, 165, 136, 18, 8)
	cb.c.sticker(burst, stickerStyle{fill: colSun, outline: colInk, shadow: colInk, outlineW: 6, shadowOff: pt{12, 12}})
	cb.c.drawArt(personaArts[cb.card.persona](st.art), artAt, 230, 6, colInk, colInk)

	cb.pill(kicker, cardMargin, kickerTop, 600, alignLeft)
	cb.c.drawLayer(badge, badgeAt, -4)
	cb.plain(tagline, cardMargin, tagTop, cardContentW, alignLeft)
	return nil
}

// recapCardImage is a rendered card, PNG-encoded.
type recapCardImage struct {
	name string
	png  []byte
}

// renderRecapCards renders the deck to PNGs named NN-<slug>.png, in deck order.
func renderRecapCards(cards []recapCard, progress recapProgress) ([]recapCardImage, error) {
	const stage = "Rendering your recap cards"
	progress.stage(stage)
	images := make([]recapCardImage, 0, len(cards))
	for i, card := range cards {
		progress.count(stage, i+1, len(cards))
		c, err := renderRecapCard(card, i+1, len(cards))
		if err != nil {
			return nil, fmt.Errorf("failed to render %s card: %w", card.slug, err)
		}
		data, err := imageio.EncodePNG(c.img)
		if err != nil {
			return nil, fmt.Errorf("failed to encode %s card: %w", card.slug, err)
		}
		images = append(images, recapCardImage{name: fmt.Sprintf("%02d-%s.png", i+1, card.slug), png: data})
	}
	return images, nil
}
