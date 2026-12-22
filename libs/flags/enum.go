package flags

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/pflag"
)

// Enum is a [pflag.Value] that sets an enum field of a request of the modular Go SDK
// (github.com/databricks/sdk-go). It accepts the values of the classic SDK's enum, fails
// on any other one with that enum's error, and reports the enum's type name, so its help
// is the same as the classic flag's.
type Enum[T ~string] struct {
	p        *T
	typeName string
	values   []string
}

// EnumVar defines a flag that sets *p to one of values, as fs.Var defines one with an
// enum of the classic SDK whose type is named typeName and whose values are values, in
// their order.
func EnumVar[T ~string](
	fs *pflag.FlagSet,
	p *T,
	name, typeName, usage string,
	values ...string,
) {
	fs.Var(&Enum[T]{p: p, typeName: typeName, values: values}, name, usage)
}

func (v *Enum[T]) String() string {
	return string(*v.p)
}

func (v *Enum[T]) Set(s string) error {
	if !slices.Contains(v.values, s) {
		quoted := make([]string, len(v.values))
		for i, value := range v.values {
			quoted[i] = `"` + value + `"`
		}
		return fmt.Errorf(`value "%s" is not one of %s`, s, strings.Join(quoted, ", "))
	}
	*v.p = T(s)
	return nil
}

func (v *Enum[T]) Type() string {
	return v.typeName
}
