package termemu

import "strings"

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
)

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
