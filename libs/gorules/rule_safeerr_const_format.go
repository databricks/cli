package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

// SafeErrConstFormat requires a constant format in the functions whose format
// string is reported to telemetry as free of user data (libs/safeerr). A format
// built from values would send those values as safe.
func SafeErrConstFormat(m dsl.Matcher) {
	m.Import("github.com/databricks/cli/libs/safeerr")
	m.Import("github.com/databricks/cli/libs/diag")

	m.Match(
		`safeerr.Errorf($f, $*_)`,
		`safeerr.Sprintf($f, $*_)`,
		`safeerr.New($f)`,
		`diag.Errorf($f, $*_)`,
	).
		// diag.Errorf forwards its own format to safeerr.Sprintf.
		Where(!m["f"].Const && !m.File().PkgPath.Matches(`/libs/diag$`)).
		Report(`the format of this call is reported to telemetry as safe, so it must be a constant; pass values as arguments`)
}
