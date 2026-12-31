package termemu

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyNamedKeys(t *testing.T) {
	tests := map[string]string{
		"Enter":     "\r",
		"Tab":       "\t",
		"Backspace": "\x7f",
		"Esc":       "\x1b",
		"Up":        "\x1b[A",
		"Down":      "\x1b[B",
		"Right":     "\x1b[C",
		"Left":      "\x1b[D",
		"Home":      "\x1b[H",
		"End":       "\x1b[F",
		"Delete":    "\x1b[3~",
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
		"Ctrl-C":    "\x03",
		"Ctrl-D":    "\x04",
		"Ctrl-H":    "\x08",
		"Ctrl-J":    "\x0a",
		"Ctrl-W":    "\x17",
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := Key(name)
			require.True(t, ok)
			assert.Equal(t, want, string(got))
		})
	}
}

func TestKeyUnknownName(t *testing.T) {
	got, ok := Key("NoSuchKey")
	assert.False(t, ok)
	assert.Nil(t, got)
}

func TestKeyReturnsFreshCopy(t *testing.T) {
	a, ok := Key("Enter")
	require.True(t, ok)
	a[0] = 'x'
	b, _ := Key("Enter")
	assert.Equal(t, "\r", string(b))
}

func TestKeyCtrlLetters(t *testing.T) {
	for c := 'A'; c <= 'Z'; c++ {
		got, ok := Key("Ctrl-" + string(c))
		require.True(t, ok, "Ctrl-%c", c)
		assert.Equal(t, []byte{byte(c - 'A' + 1)}, got, "Ctrl-%c", c)
	}
	for _, name := range []string{"Ctrl-", "Ctrl-AB", "Ctrl-a", "Ctrl-1"} {
		_, ok := Key(name)
		assert.False(t, ok, name)
	}
}

// The exported constants are the bytes Key returns for the same name. Ctrl
// letters are computed by Key rather than looked up, so they are checked here.
func TestKeyConstantsMatchKey(t *testing.T) {
	tests := map[string]string{
		"Enter":     KeyEnter,
		"Tab":       KeyTab,
		"Backspace": KeyBackspace,
		"Esc":       KeyEsc,
		"Ctrl-C":    KeyCtrlC,
		"Ctrl-D":    KeyCtrlD,
		"Up":        KeyUp,
		"Down":      KeyDown,
		"Right":     KeyRight,
		"Left":      KeyLeft,
		"Home":      KeyHome,
		"End":       KeyEnd,
		"Delete":    KeyDelete,
		"Ctrl-A":    KeyCtrlA,
		"Ctrl-B":    KeyCtrlB,
		"Ctrl-E":    KeyCtrlE,
		"Ctrl-F":    KeyCtrlF,
		"Ctrl-H":    KeyCtrlH,
		"Ctrl-J":    KeyCtrlJ,
		"Ctrl-N":    KeyCtrlN,
		"Ctrl-P":    KeyCtrlP,
		"Ctrl-U":    KeyCtrlU,
		"Ctrl-W":    KeyCtrlW,
	}
	for name, constant := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := Key(name)
			require.True(t, ok)
			assert.Equal(t, constant, string(got))
		})
	}
}
