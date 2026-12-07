package flags

import (
	"errors"
	"strconv"

	"github.com/spf13/pflag"
)

// PtrValue is a Go type of a scalar field that the modular Go SDK
// (github.com/databricks/sdk-go) holds in a pointer.
type PtrValue interface {
	string | bool | int | int64 | float64
}

// Ptr is a [pflag.Value] that sets a pointer field of a request of the modular Go SDK. It
// parses its value, formats its default and reports its type as pflag's own flag of type
// T does, so its help is the same. A zero value, such as "" or 0, leaves the field nil:
// the classic SDK leaves out a value field that holds its zero value, so both send the
// same request.
type Ptr[T PtrValue] struct {
	p **T
}

// PtrVar defines a flag that sets *p, as fs.StringVar, fs.BoolVar, fs.IntVar, fs.Int64Var
// and fs.Float64Var define one that sets a value field.
func PtrVar[T PtrValue](fs *pflag.FlagSet, p **T, name, usage string) {
	f := fs.VarPF(&Ptr[T]{p: p}, name, "", usage)
	var zero T
	if _, ok := any(zero).(bool); ok {
		// As fs.BoolVar does, so that the flag needs no value.
		f.NoOptDefVal = "true"
	}
}

func (v *Ptr[T]) String() string {
	var value T
	if *v.p != nil {
		value = **v.p
	}
	switch value := any(value).(type) {
	case string:
		return value
	case bool:
		return strconv.FormatBool(value)
	case int:
		return strconv.Itoa(value)
	case int64:
		return strconv.FormatInt(value, 10)
	default:
		return strconv.FormatFloat(value.(float64), 'g', -1, 64)
	}
}

func (v *Ptr[T]) Set(s string) error {
	// Each parses its value and fails as pflag's own flag of its type does.
	var value T
	var err error
	switch p := any(&value).(type) {
	case *string:
		*p = s
	case *bool:
		if *p, err = strconv.ParseBool(s); err != nil {
			return errors.New("must be true or false")
		}
	case *int:
		var parsed int64
		if parsed, err = strconv.ParseInt(s, 0, 0); err != nil {
			return errors.New("must be an integer")
		}
		*p = int(parsed)
	case *int64:
		if *p, err = strconv.ParseInt(s, 0, 64); err != nil {
			return errors.New("must be an integer")
		}
	case *float64:
		if *p, err = strconv.ParseFloat(s, 64); err != nil {
			return errors.New("must be a number")
		}
	}
	var zero T
	if value == zero {
		*v.p = nil
		return nil
	}
	*v.p = &value
	return nil
}

// IsBoolFlag reports whether the flag needs no value, which pflag's help shows for a
// bool.
func (v *Ptr[T]) IsBoolFlag() bool {
	var zero T
	_, ok := any(zero).(bool)
	return ok
}

func (v *Ptr[T]) Type() string {
	var zero T
	switch any(zero).(type) {
	case string:
		return "string"
	case bool:
		return "bool"
	case int:
		return "int"
	case int64:
		return "int64"
	default:
		return "float64"
	}
}
