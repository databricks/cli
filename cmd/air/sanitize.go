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
	return textutil.EscapeControlOneLine(s)
}
