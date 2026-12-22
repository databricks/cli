package termemu

import (
	"strings"
	"time"
)

// The bytes a terminal sends for the keys the test harnesses type. Cursor keys
// use the normal mode (CSI) forms, which is what the programs under test enable
// by default. They are exported so that the harnesses name the same bytes
// Key returns, rather than keeping a copy of their own.
const (
	KeyEnter     = "\r"
	KeyTab       = "\t"
	KeyBackspace = "\x7f"
	KeyEsc       = "\x1b"
	KeyCtrlC     = "\x03"
	KeyCtrlD     = "\x04"
	KeyUp        = "\x1b[A"
	KeyDown      = "\x1b[B"
	KeyRight     = "\x1b[C"
	KeyLeft      = "\x1b[D"
	KeyHome      = "\x1b[H"
	KeyEnd       = "\x1b[F"
	KeyDelete    = "\x1b[3~"
	KeyCtrlA     = "\x01"
	KeyCtrlB     = "\x02"
	KeyCtrlE     = "\x05"
	KeyCtrlF     = "\x06"
	KeyCtrlH     = "\x08"
	KeyCtrlJ     = "\x0a"
	KeyCtrlN     = "\x0e"
	KeyCtrlP     = "\x10"
	KeyCtrlU     = "\x15"
	KeyCtrlW     = "\x17"

	// Modified keys in the encodings terminals send for them. Legacy terminals
	// prefix Alt combinations with Esc; terminals with the kitty keyboard
	// protocol or xterm's modifyOtherKeys enabled send CSI forms.
	KeyAltEnter                 = "\x1b\r"
	KeyAltLeft                  = "\x1b[1;3D"
	KeyAltF                     = "\x1bf"
	KeyShiftEnterKitty          = "\x1b[13;2u"
	KeyShiftEnterModifyOtherKey = "\x1b[27;2;13~"
	KeyEscKitty                 = "\x1b[27u"
)

// EscDisambiguationDelay is how long a harness waits after writing a lone Esc.
// The kernel pipe does not keep write boundaries, so a follow-up write can land
// in the same read, and bubbletea parses "\x1b" followed by a letter as
// Alt+letter (bubbletea key.go: any "\x1b" with a trailing byte is an Alt
// modifier; only a buffer of exactly "\x1b" becomes KeyEscape). KeyAltEnter and
// KeyAltF are Esc-prefixed too, but they are written in one piece, so the Esc is
// never alone in a read. The other keys are single non-Esc bytes or complete CSI
// sequences, whose terminator ends the parse before any follow-up byte matters.
//
// bubbletea v2 also holds a lone Esc until ultraviolet's EscTimeout expires, and
// that timer starts when the reader receives the byte, not when the write
// happens. bubbletea leaves the timeout at ultraviolet's DefaultEscTimeout of 50
// ms and does not expose it (charm.land/bubbletea/v2 v2.1.1 tty.go:75;
// ultraviolet terminal_reader.go:27,49). A reader that is slow to receive the
// byte delays it further, and so does a re-arm: when the timer fires and
// time.Now() is not yet after the deadline set at the read, the reader starts
// it again instead of resolving the Esc (terminal_reader.go:176,196). On Linux
// the test passes from just above 50 ms, but at 100 ms Windows runners still
// merged the next key into Alt+key (TestSelectBaseline_EscKey). Which of the
// two delays caused that is not known, and 250 ms is a margin, not a measured
// bound. v1 has no such timeout, so there it only needs to beat the next write.
const EscDisambiguationDelay = 250 * time.Millisecond

// keyTable maps names to the bytes a terminal sends. Ctrl letters are not in
// it: Key computes them from the letter.
var keyTable = map[string]string{
	"Enter":     KeyEnter,
	"Tab":       KeyTab,
	"Backspace": KeyBackspace,
	"Esc":       KeyEsc,
	"Up":        KeyUp,
	"Down":      KeyDown,
	"Right":     KeyRight,
	"Left":      KeyLeft,
	"Home":      KeyHome,
	"End":       KeyEnd,
	"Delete":    KeyDelete,
	"Insert":    "\x1b[2~",
	"PageUp":    "\x1b[5~",
	"PageDown":  "\x1b[6~",
	"Space":     " ",
	"F1":        "\x1bOP",
	"F2":        "\x1bOQ",
	"F3":        "\x1bOR",
	"F4":        "\x1bOS",
	"F5":        "\x1b[15~",
	"F6":        "\x1b[17~",
	"F7":        "\x1b[18~",
	"F8":        "\x1b[19~",
	"F9":        "\x1b[20~",
	"F10":       "\x1b[21~",
	"F11":       "\x1b[23~",
	"F12":       "\x1b[24~",
}

// Key returns the bytes a terminal sends for a named key, such as "Enter",
// "Up", "F1" or "Ctrl-C". The bool is false for an unknown name. The returned
// slice is a fresh copy, so the caller may modify it.
func Key(name string) ([]byte, bool) {
	if letter, ok := strings.CutPrefix(name, "Ctrl-"); ok && len(letter) == 1 && letter[0] >= 'A' && letter[0] <= 'Z' {
		return []byte{letter[0] - 'A' + 1}, true
	}
	b, ok := keyTable[name]
	if !ok {
		return nil, false
	}
	return []byte(b), true
}
