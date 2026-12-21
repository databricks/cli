package sdkgo

import (
	"strings"

	"github.com/databricks/sdk-go/core/types"
	"github.com/spf13/pflag"
)

// SetFieldMask sets *p to the field mask of paths, the comma-separated paths that the
// classic command sends, as in "display_name,description". sdk-go's mask fails on an
// empty path, as after a trailing or doubled comma, and on one that isn't a field of T.
// It sorts and deduplicates the others, leaves out a path under another path that it
// holds, and holds only "*" when one of them is "*".
func SetFieldMask[T any](p **types.FieldMask[T], paths string) error {
	var list []string
	if paths != "" {
		list = strings.Split(paths, ",")
	}
	mask, err := types.NewFieldMask[T](list...)
	if err != nil {
		return err
	}
	*p = mask
	return nil
}

// FieldMask is a [pflag.Value] that sets a field mask of a request of sdk-go with
// SetFieldMask, where the classic command has a string flag. An empty value leaves the
// field nil, since the classic SDK leaves out an empty string.
type FieldMask[T any] struct {
	p **types.FieldMask[T]
}

// FieldMaskVar defines a flag that sets *p, as fs.StringVar defines one that sets a
// string field.
func FieldMaskVar[T any](fs *pflag.FlagSet, p **types.FieldMask[T], name, usage string) {
	fs.Var(&FieldMask[T]{p: p}, name, usage)
}

func (v *FieldMask[T]) String() string {
	if *v.p == nil {
		return ""
	}
	return (*v.p).String()
}

func (v *FieldMask[T]) Set(s string) error {
	if s == "" {
		*v.p = nil
		return nil
	}
	return SetFieldMask(v.p, s)
}

// Type is that of the classic command's string flag, which help shows.
func (v *FieldMask[T]) Type() string {
	return "string"
}
