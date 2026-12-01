package cmdio

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// RunHuhField runs one huh field the way field.Run does, but with the context's
// input and stderr and the color profile of stderr, so a form matches the other
// TUIs. huh's WithProgramOptions replaces its program defaults, and accessible
// mode runs without a program, reading the form's own input and output, so
// both are set on the form too. huh decides accessible mode from the process's
// TERM; cmdio decides TERM=dumb from the context, so the form is told.
//
// Shift+Enter, Shift+Backspace and Shift+Delete are reported as the plain key
// for these fields (see ShiftKeysAsPlain), which assumes they are single-line:
// a multi-line Text field must not be routed through it.
//
// The reply guard is not installed. It has to inject a message when the
// terminal's answer times out, and a huh program's Send is not reachable from
// a program filter, so a missed answer would hang the quit.
func RunHuhField(ctx context.Context, field huh.Field) error {
	c := fromContext(ctx)
	form := huh.NewForm(huh.NewGroup(field)).WithShowHelp(false).WithInput(c.in).WithOutput(c.err).WithAccessible(c.capabilities.dumb)
	return form.WithProgramOptions(huhProgramOptions(ctx)...).Run()
}

func huhProgramOptions(ctx context.Context) []tea.ProgramOption {
	c := fromContext(ctx)
	in, errW := c.in, c.err
	opts := []tea.ProgramOption{
		tea.WithInput(in),
		tea.WithOutput(errW),
		tea.WithColorProfile(teaColorProfile(fromContext(ctx).capabilities, SupportsColor(ctx, errW))),
		tea.WithFilter(ShiftKeysAsPlain),
	}
	return append(opts, teaContextOptions(ctx, errW, nil)...)
}

// ShiftKeysAsPlain is a program filter (tea.WithFilter) that reports
// Shift+Enter, Shift+Backspace and Shift+Delete as the plain key, for programs
// that run a huh form outside RunHuhField. Terminals with the kitty keyboard
// protocol send these chords as distinct keys: huh takes Shift+Enter as a
// newline only in a multi-line text area, and bubbles' textinput binds only
// the plain Backspace and Delete, so the chords would do nothing. The CLI's
// forms use Input, Select, Confirm and MultiSelect fields, none of them
// multi-line, so the chords should act like the plain key, as teainput.KeyName
// makes them do in cmdio's own models. Only the Shift bit is cleared: with
// Caps Lock or Num Lock on, the chord carries those bits too, and Keystroke
// leaves them out of the name.
func ShiftKeysAsPlain(_ tea.Model, msg tea.Msg) tea.Msg {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return msg
	}
	switch k.Keystroke() {
	case "shift+enter", "shift+backspace", "shift+delete":
		k.Mod &^= tea.ModShift
		return k
	}
	return msg
}
