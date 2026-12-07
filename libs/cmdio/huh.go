package cmdio

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// RunHuhField runs one huh field the way field.Run does, but with the context's
// input and stderr and the color profile of stderr, so a form matches the other
// TUIs. The form runs in a program built by NewTeaProgram rather than its own
// (see huhModel), so it is under the reply guard like cmdio's other programs
// and learns the terminal's background. Accessible mode runs without a
// program, reading the form's own input and output, so both are set on the
// form. huh decides accessible mode from the process's TERM; cmdio decides
// TERM=dumb from the context, so the form is told.
//
// Shift+Enter, Shift+Backspace and Shift+Delete are reported as the plain key
// for these fields (see ShiftKeysAsPlain), which assumes they are single-line:
// a multi-line Text field must not be routed through it.
func RunHuhField(ctx context.Context, field huh.Field) error {
	c := fromContext(ctx)
	form := huh.NewForm(huh.NewGroup(field)).WithShowHelp(false).WithInput(c.in).WithOutput(c.err)
	if c.capabilities.dumb {
		return form.WithAccessible(true).Run()
	}
	return runHuhForm(ctx, form)
}

// runHuhForm is huh's Form.run (charm.land/huh/v2 form.go) with cmdio's
// program in place of the one huh builds: the quit on submit, the interrupt on
// cancel and the errors the result maps to are huh's own. Form.run also maps
// tea.ErrProgramKilled to huh.ErrTimeout; that is for the form's timeout,
// which RunHuhField does not set, so here a killed program is an error.
func runHuhForm(ctx context.Context, form *huh.Form) error {
	c := fromContext(ctx)
	form.SubmitCmd = tea.Quit
	form.CancelCmd = tea.Interrupt
	p := NewTeaProgram(huhModel{form: form}, c.in, c.err, ShiftKeysAsPlain, huhProgramOptions(ctx)...)
	_, err := p.Run()
	if form.State == huh.StateAborted || errors.Is(err, tea.ErrInterrupted) {
		return huh.ErrUserAborted
	}
	if err != nil {
		return fmt.Errorf("huh: %w", err)
	}
	return nil
}

// huhModel runs a *huh.Form as a tea.Model. huh v2 applies the terminal's
// background to its themes when it receives tea.BackgroundColorMsg, but its
// Init never asks for it and Bubble Tea v2 queries the background only on
// request, so a form run through Form.Run styles itself for a light terminal.
// Init asks. The View is what huh's own program shows: the form's text, with
// focus reporting on, and no cursor, as Form.View returns a string.
type huhModel struct {
	form *huh.Form
}

func (m huhModel) Init() tea.Cmd {
	return tea.Batch(m.form.Init(), tea.RequestBackgroundColor)
}

func (m huhModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.form.Update(msg)
	if f, ok := next.(*huh.Form); ok {
		m.form = f
	}
	return m, cmd
}

func (m huhModel) View() tea.View {
	var v tea.View
	v.ReportFocus = true
	v.SetContent(m.form.View())
	return v
}

// huhProgramOptions returns the options for a form's program beyond the
// streams and the filter, which NewTeaProgram owns.
func huhProgramOptions(ctx context.Context) []tea.ProgramOption {
	c := fromContext(ctx)
	opts := []tea.ProgramOption{
		tea.WithColorProfile(teaColorProfile(c.capabilities, SupportsColor(ctx, c.err))),
	}
	return append(opts, teaContextOptions(ctx, c.err, nil)...)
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
