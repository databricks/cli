// Package decodebench compares ways to decode *yaml.Node into config.Root
// with a side channel (locations, pending references, presence) and
// diagnostics. See README.md.
package decodebench

import (
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"github.com/databricks/cli/internal/decodebench/gen"
	"github.com/databricks/cli/internal/decodebench/combin"
	"github.com/databricks/cli/internal/decodebench/refl"
	"github.com/databricks/cli/internal/decodebench/table"
	"github.com/databricks/cli/internal/decodebench/unsafetab"
	"go.yaml.in/yaml/v4"
)

type DecodeFunc func(file string, doc *yaml.Node, out *config.Root) *core.Result

type Decoder struct {
	Name   string
	Decode DecodeFunc
}

// Decoders lists the approaches that produce the side channel. The first one
// is the reference for the equivalence test.
var Decoders = []Decoder{
	{"refl", refl.Decode},
	{"gen", gen.Decode},
	{"unsafetab", unsafetab.Decode},
	{"combin", combin.Decode},
	{"table_unsafe", table.DecodeUnsafe},
	{"table_setters", table.DecodeSetters},
	{"table_reflect", table.DecodeReflect},
}
