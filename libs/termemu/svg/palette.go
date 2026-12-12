package svg

import "image/color"

// Theme is the page a screen is drawn on. ptytest sets it from --background, so
// an image shows the screen the way the program was told to expect it.
type Theme int

const (
	// ThemeDark is white text on a near-black page, the default.
	ThemeDark Theme = iota
	// ThemeLight is black text on white.
	ThemeLight
)

// Colors returns the default text and page colors the theme draws with. A terminal
// reports them to the program (OSC 10 and 11), so a program that paints the reported
// background draws the same color as the page.
func (t Theme) Colors() (fg, bg color.Color) {
	p := themePalettes[t]
	return rgb(p.fg), rgb(p.bg)
}

func rgb(v uint32) color.Color {
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

// palette is what a theme draws with: the page, the default text and the ANSI
// colors 0 to 15 as 0xRRGGBB. The 256-color cube and gray ramp are the same in
// every theme.
type palette struct {
	bg, fg uint32
	ansi   [16]uint32
}

// themePalettes are VS Code's default terminal palettes. The terminal that
// produced the bytes is unknown, so any table is a rendering choice; these are
// chosen because the images are read on a page in the same editor's colors.
// Black and bright black on the dark page are lifted to #6b6b6b and #808080,
// because VS Code's #000000 and #666666 are below 3:1 against #1e1e1e.
var themePalettes = [...]palette{
	ThemeDark: {
		bg: 0x1e1e1e,
		fg: 0xd4d4d4,
		ansi: [16]uint32{
			0x6b6b6b, 0xcd3131, 0x0dbc79, 0xe5e510, 0x2472c8, 0xbc3fbc, 0x11a8cd, 0xe5e5e5,
			0x808080, 0xf14c4c, 0x23d18b, 0xf5f543, 0x3b8eea, 0xd670d6, 0x29b8db, 0xe5e5e5,
		},
	},
	ThemeLight: {
		bg: 0xffffff,
		fg: 0x000000,
		ansi: [16]uint32{
			0x000000, 0xcd3131, 0x00bc00, 0x949800, 0x0451a5, 0xbc05bc, 0x0598bc, 0x555555,
			0x666666, 0xcd3131, 0x14ce14, 0xb5ba00, 0x0451a5, 0xbc05bc, 0x0598bc, 0xa5a5a5,
		},
	},
}

// cubeLevels are the channel values of the 6x6x6 color cube, colors 16-231.
var cubeLevels = [6]uint32{0x00, 0x5f, 0x87, 0xaf, 0xd7, 0xff}

// paletteRGB returns the 0xRRGGBB value of a 256-color palette entry: the ANSI
// table for 0-15, the 6x6x6 cube for 16-231 and the gray ramp for 232-255.
func paletteRGB(ansi *[16]uint32, i uint8) uint32 {
	switch {
	case i < 16:
		return ansi[i]
	case i < 232:
		n := uint32(i - 16)
		return cubeLevels[n/36]<<16 | cubeLevels[n/6%6]<<8 | cubeLevels[n%6]
	default:
		v := uint32(8 + 10*(i-232))
		return v<<16 | v<<8 | v
	}
}
