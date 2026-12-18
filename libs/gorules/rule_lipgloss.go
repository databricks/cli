package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

// NoTermenvHyperlink routes OSC 8 links through cmdio.Hyperlink. termenv is
// still a direct dependency (libs/cmdio decides color with it), so the call
// stays available, but only cmdio.Hyperlink's output is stripped by a
// color-less Renderer.Writer.
func NoTermenvHyperlink(m dsl.Matcher) {
	m.Match(`termenv.Hyperlink($*_)`).
		Report(`Do not use termenv.Hyperlink; use cmdio.Hyperlink`)
}
