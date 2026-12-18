package teainput_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
)

func key(k tea.Key) tea.Msg { return tea.KeyPressMsg(k) }

func TestDecode(t *testing.T) {
	cases := []struct {
		name string
		msg  tea.Msg
		want teainput.Event
	}{
		{
			name: "rune",
			msg:  key(tea.Key{Code: 'a', Text: "a"}),
			want: teainput.Event{Key: "a", Text: "a"},
		},
		{
			name: "shifted rune",
			msg:  key(tea.Key{Code: 'q', ShiftedCode: 'Q', Mod: tea.ModShift, Text: "Q"}),
			want: teainput.Event{Key: "Q", Text: "Q"},
		},
		{
			name: "alt rune",
			msg:  key(tea.Key{Code: 'f', Mod: tea.ModAlt}),
			want: teainput.Event{Key: "alt+f"},
		},
		{
			name: "space",
			msg:  key(tea.Key{Code: tea.KeySpace, Text: " "}),
			want: teainput.Event{Key: "space", Text: " "},
		},
		{
			name: "alt space",
			msg:  key(tea.Key{Code: tea.KeySpace, Mod: tea.ModAlt}),
			want: teainput.Event{Key: "alt+space"},
		},
		{
			name: "enter",
			msg:  key(tea.Key{Code: tea.KeyEnter}),
			want: teainput.Event{Key: "enter"},
		},
		{
			name: "shift+enter",
			msg:  key(tea.Key{Code: tea.KeyEnter, Mod: tea.ModShift}),
			want: teainput.Event{Key: "enter"},
		},
		{
			name: "alt enter",
			msg:  key(tea.Key{Code: tea.KeyEnter, Mod: tea.ModAlt}),
			want: teainput.Event{Key: "alt+enter"},
		},
		{
			name: "ctrl+enter",
			msg:  key(tea.Key{Code: tea.KeyEnter, Mod: tea.ModCtrl}),
			want: teainput.Event{Key: "ctrl+enter"},
		},
		{
			name: "ctrl+j",
			msg:  key(tea.Key{Code: 'j', Mod: tea.ModCtrl}),
			want: teainput.Event{Key: "ctrl+j"},
		},
		{
			name: "ctrl+c",
			msg:  key(tea.Key{Code: 'c', Mod: tea.ModCtrl}),
			want: teainput.Event{Key: "ctrl+c"},
		},
		// Esc then Ctrl+C in one read is Alt+Ctrl+C to Bubble Tea; it still cancels.
		{
			name: "alt ctrl+c",
			msg:  key(tea.Key{Code: 'c', Mod: tea.ModCtrl | tea.ModAlt}),
			want: teainput.Event{Key: "ctrl+c"},
		},
		{
			name: "backspace",
			msg:  key(tea.Key{Code: tea.KeyBackspace}),
			want: teainput.Event{Key: "backspace"},
		},
		{
			name: "alt backspace",
			msg:  key(tea.Key{Code: tea.KeyBackspace, Mod: tea.ModAlt}),
			want: teainput.Event{Key: "alt+backspace"},
		},
		// Shift held while correcting uppercase input; on v1 the terminal sent
		// a plain backspace.
		{
			name: "shift+backspace",
			msg:  key(tea.Key{Code: tea.KeyBackspace, Mod: tea.ModShift}),
			want: teainput.Event{Key: "backspace"},
		},
		{
			name: "esc",
			msg:  key(tea.Key{Code: tea.KeyEscape}),
			want: teainput.Event{Key: "esc"},
		},
		{
			name: "tab",
			msg:  key(tea.Key{Code: tea.KeyTab}),
			want: teainput.Event{Key: "tab"},
		},
		{
			name: "shift+tab",
			msg:  key(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}),
			want: teainput.Event{Key: "shift+tab"},
		},
		{
			name: "delete",
			msg:  key(tea.Key{Code: tea.KeyDelete}),
			want: teainput.Event{Key: "delete"},
		},
		{
			name: "shift+delete",
			msg:  key(tea.Key{Code: tea.KeyDelete, Mod: tea.ModShift}),
			want: teainput.Event{Key: "delete"},
		},
		{
			name: "up",
			msg:  key(tea.Key{Code: tea.KeyUp}),
			want: teainput.Event{Key: "up"},
		},
		// Several runes in one read are text. They carry no key name, so a burst
		// that spells a key name is typed, not pressed.
		{
			name: "burst",
			msg:  key(tea.Key{Code: tea.KeyExtended, Text: "jk"}),
			want: teainput.Event{Text: "jk"},
		},
		{
			name: "burst enter",
			msg:  key(tea.Key{Code: tea.KeyExtended, Text: "enter"}),
			want: teainput.Event{Text: "enter"},
		},
		{
			name: "burst down",
			msg:  key(tea.Key{Code: tea.KeyExtended, Text: "down"}),
			want: teainput.Event{Text: "down"},
		},
		{
			name: "burst ctrl+c",
			msg:  key(tea.Key{Code: tea.KeyExtended, Text: "ctrl+c"}),
			want: teainput.Event{Text: "ctrl+c"},
		},
		{
			name: "paste",
			msg:  tea.PasteMsg{Content: "a b"},
			want: teainput.Event{Text: "a b", Paste: true},
		},
		{
			name: "paste enter",
			msg:  tea.PasteMsg{Content: "enter"},
			want: teainput.Event{Text: "enter", Paste: true},
		},
		{
			name: "empty paste",
			msg:  tea.PasteMsg{},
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
