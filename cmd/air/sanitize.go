package aircmd

import (
	"github.com/databricks/cli/libs/textutil"
)

// stripControl is kept so that air commands still in review keep compiling; new
// code calls textutil.EscapeControlOneLine. Remove it once the hidden air series
// has landed.
//
// Deprecated: use textutil.EscapeControlOneLine.
func stripControl(s string) string {
	return shownOneLine(s)
}

// shownOneLine is s escaped for a one-line slot, or "" when s is only control characters, so
// that a value with nothing to show is left out as an empty one is.
func shownOneLine(s string) string {
	if textutil.IsControlOnly(s) {
		return ""
	}
	return textutil.EscapeControlOneLine(s)
}
