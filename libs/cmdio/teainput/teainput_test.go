package teainput_test

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
)

func TestDecode(t *testing.T) {
	cases := []struct {
		name string
		msg  tea.Msg
		want teainput.Event
	}{
		{
			name: "rune",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")},
			want: teainput.Event{Key: "a", Text: "a"},
		},
		{
			name: "alt rune",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f"), Alt: true},
			want: teainput.Event{Key: "alt+f"},
		},
		{
			name: "alt runes",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("fb"), Alt: true},
			want: teainput.Event{},
		},
		{
			name: "space",
			msg:  tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")},
			want: teainput.Event{Key: "space", Text: " "},
		},
		{
			name: "space as rune",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")},
			want: teainput.Event{Key: "space", Text: " "},
		},
		{
			name: "alt space",
			msg:  tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" "), Alt: true},
			want: teainput.Event{Key: "alt+space"},
		},
		{
			name: "enter",
			msg:  tea.KeyMsg{Type: tea.KeyEnter},
			want: teainput.Event{Key: "enter"},
		},
		{
			name: "ctrl+j",
			msg:  tea.KeyMsg{Type: tea.KeyCtrlJ},
			want: teainput.Event{Key: "ctrl+j"},
		},
		{
			name: "ctrl+c",
			msg:  tea.KeyMsg{Type: tea.KeyCtrlC},
			want: teainput.Event{Key: "ctrl+c"},
		},
		{
			name: "ctrl+h",
			msg:  tea.KeyMsg{Type: tea.KeyCtrlH},
			want: teainput.Event{Key: "ctrl+h"},
		},
		{
			name: "backspace",
			msg:  tea.KeyMsg{Type: tea.KeyBackspace},
			want: teainput.Event{Key: "backspace"},
		},
		{
			name: "alt backspace",
			msg:  tea.KeyMsg{Type: tea.KeyBackspace, Alt: true},
			want: teainput.Event{Key: "alt+backspace"},
		},
		{
			name: "alt ctrl+h",
			msg:  tea.KeyMsg{Type: tea.KeyCtrlH, Alt: true},
			want: teainput.Event{Key: "alt+ctrl+h"},
		},
		{
			name: "esc",
			msg:  tea.KeyMsg{Type: tea.KeyEsc},
			want: teainput.Event{Key: "esc"},
		},
		{
			name: "tab",
			msg:  tea.KeyMsg{Type: tea.KeyTab},
			want: teainput.Event{Key: "tab"},
		},
		{
			name: "alt tab",
			msg:  tea.KeyMsg{Type: tea.KeyTab, Alt: true},
			want: teainput.Event{Key: "alt+tab"},
		},
		{
			name: "shift+tab",
			msg:  tea.KeyMsg{Type: tea.KeyShiftTab},
			want: teainput.Event{Key: "shift+tab"},
		},
		{
			name: "delete",
			msg:  tea.KeyMsg{Type: tea.KeyDelete},
			want: teainput.Event{Key: "delete"},
		},
		{
			name: "up",
			msg:  tea.KeyMsg{Type: tea.KeyUp},
			want: teainput.Event{Key: "up"},
		},
		{
			name: "alt enter",
			msg:  tea.KeyMsg{Type: tea.KeyEnter, Alt: true},
			want: teainput.Event{Key: "alt+enter"},
		},
		// Esc then Ctrl+C in one read is Alt+Ctrl+C to Bubble Tea; it still cancels.
		{
			name: "alt ctrl+c",
			msg:  tea.KeyMsg{Type: tea.KeyCtrlC, Alt: true},
			want: teainput.Event{Key: "ctrl+c"},
		},
		{
			name: "alt left",
			msg:  tea.KeyMsg{Type: tea.KeyLeft, Alt: true},
			want: teainput.Event{Key: "alt+left"},
		},
		// Several runes in one read are text. They carry no key name, so a burst
		// that spells a key name is typed, not pressed.
		{
			name: "burst",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jk")},
			want: teainput.Event{Text: "jk"},
		},
		{
			name: "burst enter",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")},
			want: teainput.Event{Text: "enter"},
		},
		{
			name: "burst down",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("down")},
			want: teainput.Event{Text: "down"},
		},
		{
			name: "burst ctrl+c",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ctrl+c")},
			want: teainput.Event{Text: "ctrl+c"},
		},
		{
			name: "paste",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a b"), Paste: true},
			want: teainput.Event{Text: "a b", Paste: true},
		},
		{
			name: "paste enter",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter"), Paste: true},
			want: teainput.Event{Text: "enter", Paste: true},
		},
		{
			name: "empty paste",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Paste: true},
			want: teainput.Event{Paste: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := teainput.Decode(tc.msg)
			assert.True(t, ok)
			assert.Equal(t, tc.want, got)
		})
	}

	_, ok := teainput.Decode(tea.WindowSizeMsg{})
	assert.False(t, ok)
}
