package termemu

import (
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// charsets mirrors the character-set state of x/vt, which it does not expose: the
// set designated to each of G0 to G3, the sets invoked into GL and GR, and a pending
// single shift. A preview draws the held run on another emulator, and the run's
// characters are mapped through this state when they commit, so the preview has to
// start from the same state.
type charsets struct {
	// designated holds the final byte of the designation of each set: 'A' for UK and
	// '0' for line drawing. Zero is US ASCII, the default.
	designated [4]byte
	gl, gr     int
	// single is the set a single shift (SS2, SS3) selects for the next character, or
	// zero when there is none.
	single int
}

func defaultCharsets() charsets {
	return charsets{gr: 1}
}

// watch follows the escape sequences that change the state, as x/vt handles
// them. Each handler returns false, so x/vt runs its own handler after it. The
// control characters SI, SO, SS2 and SS3 have no public hook in x/vt, so the screen
// follows them in commitTokens (see control).
func (c *charsets) watch(emu *vt.Emulator) {
	for set, inter := range []byte("()*+") {
		for _, final := range []byte("AB0") {
			emu.RegisterEscHandler(ansi.Command(0, inter, final), func() bool {
				c.designated[set] = final
				if final == 'B' {
					c.designated[set] = 0
				}
				return false
			})
		}
	}
	for final, shift := range map[byte]func(){
		'n': func() { c.gl = 2 }, // LS2
		'o': func() { c.gl = 3 }, // LS3
		'~': func() { c.gr = 1 }, // LS1R
		'}': func() { c.gr = 2 }, // LS2R
		'|': func() { c.gr = 3 }, // LS3R
	} {
		emu.RegisterEscHandler(int(final), func() bool {
			shift()
			return false
		})
	}
}

// control follows a control character that x/vt handles as a shift.
func (c *charsets) control(b byte) {
	switch b {
	case ansi.SO:
		c.gl = 1
	case ansi.SI:
		c.gl = 0
	case ansi.SS2:
		c.single = 2
	case ansi.SS3:
		c.single = 3
	}
}

// replay returns the sequences that bring a reset emulator to this state.
func (c *charsets) replay() string {
	var b []byte
	for set, final := range c.designated {
		if final != 0 {
			b = append(b, ansi.ESC, "()*+"[set], final)
		}
	}
	switch c.gl {
	case 1:
		b = append(b, ansi.SO)
	case 2:
		b = append(b, ansi.ESC, 'n')
	case 3:
		b = append(b, ansi.ESC, 'o')
	}
	switch c.gr {
	case 2:
		b = append(b, ansi.ESC, '}')
	case 3:
		b = append(b, ansi.ESC, '|')
	}
	switch c.single {
	case 2:
		b = append(b, ansi.SS2)
	case 3:
		b = append(b, ansi.SS3)
	}
	return string(b)
}
