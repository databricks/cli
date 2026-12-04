package wrapup2026

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/vector"
)

// This file holds the vector primitives the wrap-up cards are drawn with:
// polygons, fills and strokes, stickers, backgrounds, and the illustrations.
// Shapes are flattened to polygons up front so they can be rotated and offset
// with plain point math before rasterizing.

type pt struct{ x, y float64 }

// poly is a closed polygon, or an open polyline when stroked with closed=false.
type poly []pt

// segmentsPerRadius sets how finely curves are flattened: one segment per this
// many pixels of radius keeps edges smooth without needless points.
const segmentsPerRadius = 2.5

func arcSegments(r float64) int {
	return max(16, min(160, int(r/segmentsPerRadius)))
}

// ellipse returns an ellipse centered on c.
func ellipse(c pt, rx, ry float64) poly {
	n := arcSegments(max(rx, ry))
	p := make(poly, n)
	for i := range n {
		a := 2 * math.Pi * float64(i) / float64(n)
		p[i] = pt{c.x + rx*math.Cos(a), c.y + ry*math.Sin(a)}
	}
	return p
}

func circle(c pt, r float64) poly {
	return ellipse(c, r, r)
}

// arc returns points on a circle from angle a0 to a1 (radians, clockwise on
// screen since y points down).
func arc(c pt, r, a0, a1 float64) poly {
	n := max(4, int(float64(arcSegments(r))*math.Abs(a1-a0)/(2*math.Pi)))
	p := make(poly, n+1)
	for i := range n + 1 {
		a := a0 + (a1-a0)*float64(i)/float64(n)
		p[i] = pt{c.x + r*math.Cos(a), c.y + r*math.Sin(a)}
	}
	return p
}

// roundRect returns a rectangle with corner radius r.
func roundRect(x0, y0, x1, y1, r float64) poly {
	r = min(r, (x1-x0)/2, (y1-y0)/2)
	var p poly
	p = append(p, arc(pt{x1 - r, y0 + r}, r, -math.Pi/2, 0)...)
	p = append(p, arc(pt{x1 - r, y1 - r}, r, 0, math.Pi/2)...)
	p = append(p, arc(pt{x0 + r, y1 - r}, r, math.Pi/2, math.Pi)...)
	p = append(p, arc(pt{x0 + r, y0 + r}, r, math.Pi, 3*math.Pi/2)...)
	return p
}

// starburst returns a star with the given number of points; rot is in degrees.
func starburst(c pt, outer, inner float64, points int, rot float64) poly {
	p := make(poly, 2*points)
	for i := range 2 * points {
		r := outer
		if i%2 == 1 {
			r = inner
		}
		a := float64(i)*math.Pi/float64(points) + rot*math.Pi/180 - math.Pi/2
		p[i] = pt{c.x + r*math.Cos(a), c.y + r*math.Sin(a)}
	}
	return p
}

// blob returns an organic rounded shape: a circle whose radius wobbles with a
// few low-frequency harmonics. The same seed always gives the same blob.
func blob(c pt, r float64, seed uint32) poly {
	n := arcSegments(r)
	p := make(poly, n)
	phase := [3]float64{hashUnit(seed, 1) * 2 * math.Pi, hashUnit(seed, 2) * 2 * math.Pi, hashUnit(seed, 3) * 2 * math.Pi}
	for i := range n {
		a := 2 * math.Pi * float64(i) / float64(n)
		k := 1 + 0.09*math.Sin(2*a+phase[0]) + 0.06*math.Sin(3*a+phase[1]) + 0.04*math.Sin(5*a+phase[2])
		p[i] = pt{c.x + r*k*math.Cos(a), c.y + r*k*math.Sin(a)}
	}
	return p
}

// quadCurve samples a quadratic Bezier from p0 to p2 with control p1,
// excluding p0 so consecutive curves join without duplicate points.
func quadCurve(p0, p1, p2 pt, n int) poly {
	p := make(poly, n)
	for i := range n {
		t := float64(i+1) / float64(n)
		u := 1 - t
		p[i] = pt{u*u*p0.x + 2*u*t*p1.x + t*t*p2.x, u*u*p0.y + 2*u*t*p1.y + t*t*p2.y}
	}
	return p
}

// wave returns a horizontal sine polyline, for squiggles and liquid tops.
func wave(x0, x1, y, amp, period float64) poly {
	n := max(8, int((x1-x0)/6))
	p := make(poly, n+1)
	for i := range n + 1 {
		x := x0 + (x1-x0)*float64(i)/float64(n)
		p[i] = pt{x, y + amp*math.Sin(2*math.Pi*(x-x0)/period)}
	}
	return p
}

// transform scales p about the origin, rotates it by deg, then moves the
// origin to c. Illustrations are authored in unit space and placed with this.
func (p poly) transform(c pt, scale, deg float64) poly {
	s, co := math.Sincos(deg * math.Pi / 180)
	out := make(poly, len(p))
	for i, q := range p {
		x, y := q.x*scale, q.y*scale
		out[i] = pt{c.x + x*co - y*s, c.y + x*s + y*co}
	}
	return out
}

func (p poly) offset(d pt) poly {
	return p.transform(d, 1, 0)
}

func (p poly) bounds() image.Rectangle {
	r := image.Rectangle{Min: image.Pt(math.MaxInt32, math.MaxInt32), Max: image.Pt(math.MinInt32, math.MinInt32)}
	for _, q := range p {
		r.Min.X = min(r.Min.X, int(math.Floor(q.x)))
		r.Min.Y = min(r.Min.Y, int(math.Floor(q.y)))
		r.Max.X = max(r.Max.X, int(math.Ceil(q.x))+1)
		r.Max.Y = max(r.Max.Y, int(math.Ceil(q.y))+1)
	}
	return r
}

// signedArea is positive for clockwise polygons on screen.
func (p poly) signedArea() float64 {
	var a float64
	for i, q := range p {
		r := p[(i+1)%len(p)]
		a += q.x*r.y - r.x*q.y
	}
	return a / 2
}

// canvas is an RGBA image plus a log of the text drawn on it, which tests use
// to check every line of text against its actual backdrop.
type canvas struct {
	img   *image.RGBA
	z     vector.Rasterizer
	texts []textRun
}

func newCanvas(w, h int) *canvas {
	return &canvas{img: image.NewRGBA(image.Rect(0, 0, w, h))}
}

// fill rasterizes the union of polys in col. The rasterizer sums signed
// coverage, so overlapping shapes of opposite winding would cancel into holes;
// every polygon is rewound clockwise to make overlaps add up instead.
func (c *canvas) fill(col color.Color, polys ...poly) {
	r := image.Rectangle{}
	for _, p := range polys {
		r = r.Union(p.bounds())
	}
	r = r.Intersect(c.img.Bounds())
	if r.Empty() {
		return
	}
	c.z.Reset(r.Dx(), r.Dy())
	for _, p := range polys {
		if len(p) < 3 {
			continue
		}
		if p.signedArea() < 0 {
			p = slices.Clone(p)
			slices.Reverse(p)
		}
		ox, oy := float64(r.Min.X), float64(r.Min.Y)
		c.z.MoveTo(float32(p[0].x-ox), float32(p[0].y-oy))
		for _, q := range p[1:] {
			c.z.LineTo(float32(q.x-ox), float32(q.y-oy))
		}
		c.z.ClosePath()
	}
	c.z.Draw(c.img, r, image.NewUniform(col), image.Point{})
}

// strokePolys returns the outline of p at the given width as polygons: one
// quad per segment plus a round cap at every vertex.
func strokePolys(p poly, width float64, closed bool) []poly {
	hw := width / 2
	n := len(p)
	if !closed {
		n--
	}
	out := make([]poly, 0, 2*len(p))
	for i := range n {
		a, b := p[i], p[(i+1)%len(p)]
		dx, dy := b.x-a.x, b.y-a.y
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		nx, ny := -dy/l*hw, dx/l*hw
		out = append(out, poly{{a.x + nx, a.y + ny}, {b.x + nx, b.y + ny}, {b.x - nx, b.y - ny}, {a.x - nx, a.y - ny}})
	}
	for _, q := range p {
		out = append(out, ellipseN(q, hw, 12))
	}
	return out
}

// ellipseN is a circle with a fixed segment count, for small stroke joins.
func ellipseN(c pt, r float64, n int) poly {
	p := make(poly, n)
	for i := range n {
		a := 2 * math.Pi * float64(i) / float64(n)
		p[i] = pt{c.x + r*math.Cos(a), c.y + r*math.Sin(a)}
	}
	return p
}

func (c *canvas) stroke(col color.Color, width float64, closed bool, p poly) {
	c.fill(col, strokePolys(p, width, closed)...)
}

// sticker draws shape with a thick outline and a hard offset drop shadow, the
// die-cut sticker look used for badges, pills, and illustration parts.
type stickerStyle struct {
	fill, outline, shadow color.Color
	outlineW              float64
	shadowOff             pt
}

func (c *canvas) sticker(shape poly, s stickerStyle) {
	if s.shadow != nil {
		moved := shape.offset(s.shadowOff)
		c.fill(s.shadow, append(strokePolys(moved, 2*s.outlineW, true), moved)...)
	}
	c.stroke(s.outline, 2*s.outlineW, true, shape)
	c.fill(s.fill, shape)
}

// artPart is one piece of an illustration, in unit space (roughly -0.5..0.5).
// Filled parts get the ink outline; line parts are stroked in their own color
// with a width in unit space.
type artPart struct {
	shape poly
	fill  color.Color
	line  float64
}

// drawArt draws an illustration centered on c at size px, rotated by deg: a
// shared hard shadow first, then each part outlined and filled in order.
func (c *canvas) drawArt(parts []artPart, at pt, size, deg float64, ink, shadow color.Color) {
	outline := size * 0.022
	shadowOff := pt{size * 0.035, size * 0.035}
	var silhouette []poly
	for _, p := range parts {
		shape := p.shape.transform(at, size, deg)
		if p.line > 0 {
			silhouette = append(silhouette, strokePolys(shape.offset(shadowOff), p.line*size+2*outline, false)...)
			continue
		}
		moved := shape.offset(shadowOff)
		silhouette = append(silhouette, moved)
		silhouette = append(silhouette, strokePolys(moved, 2*outline, true)...)
	}
	c.fill(shadow, silhouette...)

	for _, p := range parts {
		shape := p.shape.transform(at, size, deg)
		if p.line > 0 {
			c.stroke(ink, p.line*size+2*outline, false, shape)
			c.stroke(p.fill, p.line*size, false, shape)
			continue
		}
		c.stroke(ink, 2*outline, true, shape)
		c.fill(p.fill, shape)
	}
}

// drawLayer composites layer onto c, rotated by deg about the layer's center,
// with the center landing on at. Text logged on the layer carries over.
func (c *canvas) drawLayer(layer *canvas, at pt, deg float64) {
	s, co := math.Sincos(deg * math.Pi / 180)
	b := layer.img.Bounds()
	cx, cy := float64(b.Dx())/2, float64(b.Dy())/2
	m := f64.Aff3{
		co, -s, at.x - (co*cx - s*cy),
		s, co, at.y - (s*cx + co*cy),
	}
	xdraw.BiLinear.Transform(c.img, m, layer.img, b, draw.Over, nil)
	for _, t := range layer.texts {
		t.layered = true
		c.texts = append(c.texts, t)
	}
}

// colorSpot is one radial color pool of a mesh-like background.
type colorSpot struct {
	at       pt
	radius   float64
	col      color.RGBA
	strength float64
}

// grainAmplitude is the per-pixel brightness jitter that gives backgrounds a
// printed texture. Kept small so the PNGs stay a reasonable size.
const grainAmplitude = 5

// paintBackground fills c with base, blends in each spot with a smooth falloff,
// and adds grain.
func (c *canvas) paintBackground(base color.RGBA, spots []colorSpot) {
	b := c.img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl := float64(base.R), float64(base.G), float64(base.B)
			for _, s := range spots {
				d := math.Hypot(float64(x)-s.at.x, float64(y)-s.at.y) / s.radius
				if d >= 1 {
					continue
				}
				t := 1 - d
				w := s.strength * t * t * (3 - 2*t)
				r += (float64(s.col.R) - r) * w
				g += (float64(s.col.G) - g) * w
				bl += (float64(s.col.B) - bl) * w
			}
			n := (hashUnit(uint32(x), uint32(y)) - 0.5) * 2 * grainAmplitude
			i := c.img.PixOffset(x, y)
			c.img.Pix[i+0] = clampByte(r + n)
			c.img.Pix[i+1] = clampByte(g + n)
			c.img.Pix[i+2] = clampByte(bl + n)
			c.img.Pix[i+3] = 0xff
		}
	}
}

func clampByte(v float64) uint8 {
	return uint8(max(0, min(255, math.Round(v))))
}

// hashUnit maps (a, b) to a deterministic pseudo-random value in [0, 1). Card
// art must be reproducible, so it never uses a seeded global generator.
func hashUnit(a, b uint32) float64 {
	h := a*0x9E3779B1 ^ b*0x85EBCA77
	h ^= h >> 15
	h *= 0x2C1B3C6D
	h ^= h >> 12
	h *= 0x297A2D39
	h ^= h >> 15
	return float64(h) / (1 << 32)
}

// confetti scatters small rotated pieces over c, skipping any that would land
// in avoid so text and chrome stay clear.
func (c *canvas) confetti(seed uint32, count int, colors []color.RGBA, ink color.Color, avoid []image.Rectangle) {
	for i := range uint32(count) {
		at := pt{hashUnit(seed, 4*i) * cardSize, hashUnit(seed, 4*i+1) * cardSize}
		size := 14 + hashUnit(seed, 4*i+2)*16
		deg := hashUnit(seed, 4*i+3) * 360
		piece := confettiPiece(int(i%4), size).transform(at, 1, deg)
		if overlapsAny(piece.bounds().Inset(-8), avoid) {
			continue
		}
		col := colors[int(i)%len(colors)]
		if i%4 == 3 {
			c.stroke(ink, 9, false, piece)
			c.stroke(col, 5, false, piece)
			continue
		}
		c.stroke(ink, 5, true, piece)
		c.fill(col, piece)
	}
}

func confettiPiece(kind int, size float64) poly {
	switch kind {
	case 0:
		return roundRect(-size/2, -size/4, size/2, size/4, size/8)
	case 1:
		return circle(pt{}, size/3)
	case 2:
		return poly{{0, -size / 2}, {size / 2, size / 2}, {-size / 2, size / 2}}
	default:
		return wave(-size, size, 0, size/4, size)
	}
}

func overlapsAny(r image.Rectangle, rs []image.Rectangle) bool {
	return slices.ContainsFunc(rs, r.Overlaps)
}

// artColors are the fills an illustration is painted with.
type artColors struct {
	primary, secondary, tertiary, highlight color.RGBA
}

func withAlpha(c color.RGBA, a uint8) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: a}
}

// Illustrations, in unit space with y pointing down.

func giftArt(k artColors) []artPart {
	return []artPart{
		{shape: roundRect(-0.4, -0.08, 0.4, 0.46, 0.04), fill: k.primary},
		{shape: roundRect(-0.47, -0.24, 0.47, -0.06, 0.04), fill: k.primary},
		{shape: roundRect(-0.07, -0.24, 0.07, 0.46, 0.01), fill: k.secondary},
		{shape: ellipse(pt{}, 0.17, 0.085).transform(pt{-0.15, -0.33}, 1, -28), fill: k.secondary},
		{shape: ellipse(pt{}, 0.17, 0.085).transform(pt{0.15, -0.33}, 1, 28), fill: k.secondary},
		{shape: circle(pt{0, -0.28}, 0.075), fill: k.tertiary},
	}
}

func rocketArt(k artColors) []artPart {
	body := poly{{0, -0.52}}
	body = append(body, quadCurve(pt{0, -0.52}, pt{0.2, -0.32}, pt{0.17, -0.02}, 10)...)
	body = append(body, pt{0.15, 0.24}, pt{-0.15, 0.24})
	body = append(body, quadCurve(pt{-0.17, -0.02}, pt{-0.2, -0.32}, pt{0, -0.52}, 10)[:9]...)
	body = slices.Insert(body, len(body)-9, pt{-0.17, -0.02})

	flame := poly{{-0.11, 0.22}}
	flame = append(flame, quadCurve(pt{-0.11, 0.22}, pt{-0.1, 0.42}, pt{0, 0.56}, 8)...)
	flame = append(flame, quadCurve(pt{0, 0.56}, pt{0.1, 0.42}, pt{0.11, 0.22}, 8)...)
	inner := flame.transform(pt{0, 0.08}, 0.6, 0)

	return []artPart{
		{shape: flame, fill: k.secondary},
		{shape: inner, fill: k.highlight},
		{shape: poly{{-0.15, 0.0}, {-0.33, 0.24}, {-0.31, 0.3}, {-0.13, 0.22}}, fill: k.secondary},
		{shape: poly{{0.15, 0.0}, {0.33, 0.24}, {0.31, 0.3}, {0.13, 0.22}}, fill: k.secondary},
		{shape: body, fill: k.primary},
		{shape: circle(pt{0, -0.16}, 0.085), fill: k.tertiary},
		{shape: roundRect(-0.03, 0.04, 0.03, 0.2, 0.03), fill: k.secondary},
	}
}

func chipArt(k artColors) []artPart {
	var parts []artPart
	for i := range 5 {
		o := -0.24 + 0.12*float64(i)
		parts = append(parts,
			artPart{shape: roundRect(o-0.03, -0.48, o+0.03, -0.3, 0.02), fill: k.tertiary},
			artPart{shape: roundRect(o-0.03, 0.3, o+0.03, 0.48, 0.02), fill: k.tertiary},
			artPart{shape: roundRect(-0.48, o-0.03, -0.3, o+0.03, 0.02), fill: k.tertiary},
			artPart{shape: roundRect(0.3, o-0.03, 0.48, o+0.03, 0.02), fill: k.tertiary},
		)
	}
	return append(parts,
		artPart{shape: roundRect(-0.36, -0.36, 0.36, 0.36, 0.07), fill: k.primary},
		artPart{shape: roundRect(-0.2, -0.2, 0.2, 0.2, 0.04), fill: k.secondary},
		artPart{shape: circle(pt{-0.26, -0.26}, 0.035), fill: k.tertiary},
		artPart{shape: poly{{-0.1, -0.06}, {0.1, -0.06}}, fill: k.primary, line: 0.035},
		artPart{shape: poly{{-0.1, 0.06}, {0.04, 0.06}}, fill: k.primary, line: 0.035},
	)
}

func chipStackArt(k artColors) []artPart {
	fills := []color.Color{k.tertiary, k.secondary, k.primary}
	var parts []artPart
	for i, f := range fills {
		y := 0.22 - 0.2*float64(i)
		x := -0.06 + 0.06*float64(i)
		parts = append(parts, artPart{shape: roundRect(x-0.4, y-0.12, x+0.4, y+0.1, 0.05), fill: f})
		for j := range 6 {
			px := x - 0.3 + 0.12*float64(j)
			parts = append(parts, artPart{shape: circle(pt{px, y - 0.01}, 0.025), fill: k.primary})
		}
	}
	parts[len(parts)-6].fill = k.secondary
	for i := range 6 {
		parts[len(parts)-1-i].fill = k.tertiary
	}
	return parts
}

func stopwatchArt(k artColors) []artPart {
	face := pt{0, 0.06}
	elapsed := append(poly{face}, arc(face, 0.32, -math.Pi/2, math.Pi*0.85)...)
	parts := []artPart{
		{shape: roundRect(-0.06, -0.52, 0.06, -0.36, 0.03), fill: k.secondary},
		{shape: roundRect(-0.13, -0.58, 0.13, -0.48, 0.04), fill: k.secondary},
		{shape: roundRect(-0.05, -0.46, 0.05, -0.3, 0.02).transform(face, 1, 45), fill: k.secondary},
		{shape: circle(face, 0.44), fill: k.primary},
		{shape: elapsed, fill: k.tertiary},
	}
	for i := range 12 {
		a := float64(i) * math.Pi / 6
		s, co := math.Sincos(a)
		parts = append(parts, artPart{shape: poly{{face.x + 0.37*co, face.y + 0.37*s}, {face.x + 0.41*co, face.y + 0.41*s}}, fill: k.secondary, line: 0.025})
	}
	return append(parts,
		artPart{shape: poly{face, {face.x, face.y - 0.27}}, fill: k.secondary, line: 0.045},
		artPart{shape: poly{face, {face.x + 0.18, face.y + 0.1}}, fill: k.secondary, line: 0.045},
		artPart{shape: circle(face, 0.05), fill: k.secondary},
	)
}

func wizardHatArt(k artColors) []artPart {
	cone := poly{{-0.3, 0.3}}
	cone = append(cone, quadCurve(pt{-0.3, 0.3}, pt{-0.12, -0.12}, pt{0.22, -0.5}, 12)...)
	cone = append(cone, quadCurve(pt{0.22, -0.5}, pt{0.1, -0.05}, pt{0.3, 0.3}, 12)...)
	return []artPart{
		{shape: ellipse(pt{0, 0.32}, 0.5, 0.13), fill: k.primary},
		{shape: cone, fill: k.primary},
		{shape: poly{{-0.27, 0.2}, {0.27, 0.2}, {0.29, 0.3}, {-0.29, 0.3}}, fill: k.secondary},
		{shape: starburst(pt{-0.04, -0.02}, 0.1, 0.045, 5, 10), fill: k.highlight},
		{shape: starburst(pt{0.1, -0.26}, 0.06, 0.028, 5, -8), fill: k.tertiary},
		{shape: starburst(pt{0.38, -0.3}, 0.08, 0.035, 4, 0), fill: k.highlight},
	}
}

func lightningArt(k artColors) []artPart {
	return []artPart{
		{shape: poly{{0.1, -0.52}, {-0.3, 0.06}, {-0.03, 0.06}, {-0.14, 0.52}, {0.3, -0.1}, {0.03, -0.1}, {0.16, -0.52}}, fill: k.secondary},
		{shape: starburst(pt{-0.32, -0.32}, 0.09, 0.035, 4, 0), fill: k.highlight},
		{shape: starburst(pt{0.34, 0.3}, 0.07, 0.028, 4, 20), fill: k.tertiary},
	}
}

func compassArt(k artColors) []artPart {
	north := poly{{0, -0.32}, {0.08, 0}, {-0.08, 0}}.transform(pt{}, 1, 35)
	south := poly{{0, 0.32}, {0.08, 0}, {-0.08, 0}}.transform(pt{}, 1, 35)
	parts := []artPart{
		{shape: circle(pt{}, 0.46), fill: k.primary},
		{shape: circle(pt{}, 0.36), fill: k.highlight},
	}
	for i := range 4 {
		a := float64(i) * math.Pi / 2
		s, co := math.Sincos(a)
		parts = append(parts, artPart{shape: poly{{0.27 * co, 0.27 * s}, {0.34 * co, 0.34 * s}}, fill: k.primary, line: 0.035})
	}
	return append(parts,
		artPart{shape: south, fill: k.primary},
		artPart{shape: north, fill: k.secondary},
		artPart{shape: circle(pt{}, 0.05), fill: k.primary},
	)
}

// beakerHalfWidth is the flask's half width at height y, below the neck.
func beakerHalfWidth(y float64) float64 {
	return 0.1 + 0.28*(y+0.15)/0.55
}

func beakerArt(k artColors) []artPart {
	glass := poly{{-0.1, -0.44}, {0.1, -0.44}, {0.1, -0.15}, {0.38, 0.36}}
	glass = append(glass, quadCurve(pt{0.38, 0.36}, pt{0.41, 0.42}, pt{0.33, 0.42}, 4)...)
	glass = append(glass, pt{-0.33, 0.42})
	glass = append(glass, quadCurve(pt{-0.33, 0.42}, pt{-0.41, 0.42}, pt{-0.38, 0.36}, 4)...)
	glass = append(glass, pt{-0.1, -0.15})

	top := 0.08
	liquid := wave(-beakerHalfWidth(top), beakerHalfWidth(top), top, 0.02, 0.18)
	liquid = append(liquid, pt{0.37, 0.37}, pt{0.32, 0.405}, pt{-0.32, 0.405}, pt{-0.37, 0.37})
	return []artPart{
		{shape: glass, fill: k.highlight},
		{shape: liquid, fill: k.tertiary},
		{shape: roundRect(-0.15, -0.52, 0.15, -0.43, 0.04), fill: k.highlight},
		{shape: circle(pt{-0.08, 0.25}, 0.04), fill: k.highlight},
		{shape: circle(pt{0.1, 0.18}, 0.03), fill: k.highlight},
		{shape: circle(pt{0.02, -0.24}, 0.045), fill: k.secondary},
		{shape: circle(pt{0.12, -0.38}, 0.03), fill: k.secondary},
		{shape: circle(pt{0.24, -0.5}, 0.05), fill: k.secondary},
	}
}

// flagWave displaces a point on the flag cloth to make it ripple.
func flagWave(x, y float64) pt {
	return pt{x, y + 0.04*math.Sin((x+0.3)*7)}
}

func flagArt(k artColors) []artPart {
	const x0, x1, y0, y1, cols, rows = -0.28, 0.44, -0.44, 0.04, 6, 4
	var cloth poly
	for i := range 13 {
		cloth = append(cloth, flagWave(x0+(x1-x0)*float64(i)/12, y0))
	}
	for i := range 13 {
		cloth = append(cloth, flagWave(x1-(x1-x0)*float64(i)/12, y1))
	}
	parts := []artPart{
		{shape: roundRect(-0.36, -0.52, -0.28, 0.52, 0.04), fill: k.secondary},
		{shape: cloth, fill: k.highlight},
	}
	w, h := (x1-x0)/cols, (y1-y0)/rows
	for r := range rows {
		for col := range cols {
			if (r+col)%2 == 1 {
				continue
			}
			ax, ay := x0+w*float64(col), y0+h*float64(r)
			parts = append(parts, artPart{shape: poly{flagWave(ax, ay), flagWave(ax+w, ay), flagWave(ax+w, ay+h), flagWave(ax, ay+h)}, fill: k.primary})
		}
	}
	return parts
}

// leaf is a pointed lens from base to tip.
func leaf(base, tip pt, width float64) poly {
	mx, my := (base.x+tip.x)/2, (base.y+tip.y)/2
	dx, dy := tip.x-base.x, tip.y-base.y
	nx, ny := -dy*width, dx*width
	p := poly{base}
	p = append(p, quadCurve(base, pt{mx + nx, my + ny}, tip, 10)...)
	return append(p, quadCurve(tip, pt{mx - nx, my - ny}, base, 10)[:9]...)
}

func gardenArt(k artColors) []artPart {
	parts := []artPart{{shape: roundRect(-0.49, 0.22, 0.49, 0.41, 0.06), fill: k.secondary}}
	for i, top := range []float64{-0.13, -0.27, -0.44} {
		x := float64(i-1) * 0.29
		parts = append(parts,
			artPart{shape: poly{{x, 0.22}, {x, top}}, fill: k.tertiary, line: 0.035},
			artPart{shape: leaf(pt{x, top + 0.13}, pt{x - 0.16, top - 0.02}, 0.48), fill: k.tertiary},
			artPart{shape: leaf(pt{x, top + 0.04}, pt{x + 0.13, top - 0.11}, 0.48), fill: k.tertiary},
		)
	}
	return parts
}

func sproutArt(k artColors) []artPart {
	return []artPart{
		{shape: quadCurve(pt{0, 0.14}, pt{-0.04, -0.06}, pt{0.02, -0.26}, 10), fill: k.tertiary, line: 0.05},
		{shape: leaf(pt{0, -0.08}, pt{-0.38, -0.3}, 0.42), fill: k.tertiary},
		{shape: leaf(pt{0.02, -0.22}, pt{0.36, -0.48}, 0.42), fill: k.tertiary},
		{shape: poly{{-0.25, 0.14}, {0.25, 0.14}, {0.19, 0.5}, {-0.19, 0.5}}, fill: k.secondary},
		{shape: roundRect(-0.3, 0.06, 0.3, 0.2, 0.04), fill: k.secondary},
		{shape: starburst(pt{0.34, -0.06}, 0.08, 0.032, 4, 0), fill: k.highlight},
		{shape: starburst(pt{-0.36, 0.06}, 0.06, 0.025, 4, 15), fill: k.highlight},
	}
}
