package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

// NoDirectTeaProgram routes Bubble Tea programs through cmdio.NewTeaProgram,
// which defers the quit until the terminal has answered Bubble Tea's startup
// queries, and owns the program filter so a caller's filter and the guard
// compose. libs/cmdio builds the guarded program itself. The call is matched
// by its result type rather than by the `tea` qualifier, so an aliased import
// is caught too. ruleguard names an imported package after its path (the
// "/v2" dropped), so the type is spelled bubbletea.Program here.
func NoDirectTeaProgram(m dsl.Matcher) {
	m.Import("charm.land/bubbletea/v2")
	m.Match(`$pkg.NewProgram($*_)`).
		Where(m["pkg"].Object.Is(`PkgName`) &&
			m["$$"].Type.Is(`*bubbletea.Program`) &&
			!m.File().PkgPath.Matches(`/libs/cmdio(_test)?$`)).
		Report(`Do not call tea.NewProgram directly; use cmdio.NewTeaProgram`)
}

// NoDirectHuhFormRun routes huh forms and fields through cmdio.RunHuhField,
// which gives the form the context's streams and color profile, the Shift-key
// filter and accessible mode. Run on its own, a form or field reads the
// process's stdin and TERM. Fields are matched by the names of huh's field
// types, so a field type added to huh needs a new pattern here. huh.Run is
// matched by its qualifier, so an aliased import is not caught.
// libs/cmdio runs the form itself.
func NoDirectHuhFormRun(m dsl.Matcher) {
	m.Import("charm.land/huh/v2")
	// Implements cannot check huh.Field here: its signatures name bubbletea
	// types that ruleguard loads separately from the checked file. A generic
	// type matches by name alone, so Select and MultiSelect cover every
	// instantiation.
	m.Match(`$f.Run()`).
		Where(m["f"].Type.Is(`*huh.Form`) &&
			!m.File().PkgPath.Matches(`/libs/cmdio(_test)?$`)).
		Report(`Do not run a huh form or field directly; use cmdio.RunHuhField`)
	m.Match(`$f.RunWithContext($_)`).
		Where(m["f"].Type.Is(`*huh.Form`) &&
			!m.File().PkgPath.Matches(`/libs/cmdio(_test)?$`)).
		Report(`Do not run a huh form or field directly; use cmdio.RunHuhField`)
	m.Match(`$f.Run()`, `$f.RunAccessible($*_)`).
		Where((m["f"].Type.Is(`huh.Field`) || m["f"].Type.Is(`*huh.Confirm`) ||
			m["f"].Type.Is(`*huh.Input`) || m["f"].Type.Is(`*huh.Text`) ||
			m["f"].Type.Is(`*huh.Note`) || m["f"].Type.Is(`*huh.FilePicker`) ||
			m["f"].Type.Is(`*huh.Select`) || m["f"].Type.Is(`*huh.MultiSelect`)) &&
			!m.File().PkgPath.Matches(`/libs/cmdio(_test)?$`)).
		Report(`Do not run a huh form or field directly; use cmdio.RunHuhField`)
	m.Match(`huh.Run($*_)`).
		Where(!m.File().PkgPath.Matches(`/libs/cmdio(_test)?$`)).
		Report(`Do not run a huh form or field directly; use cmdio.RunHuhField`)
}
