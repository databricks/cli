package flags

import "github.com/spf13/pflag"

// PtrValue is a Go type of a scalar field that the modular Go SDK
// (github.com/databricks/sdk-go) holds in a pointer.
type PtrValue interface {
	string | bool | int | int64 | float64
}

// Ptr is a [pflag.Value] that sets a pointer field of a request of the modular Go SDK. It
// delegates parsing, formatting and its type to pflag's own flag value of type T, so its
// help and errors are the same. A zero value, such as "" or 0, leaves the field nil:
// the classic SDK leaves out a value field that holds its zero value, so both send the
// same request.
type Ptr[T PtrValue] struct {
	p **T

	// value is the variable that flag, pflag's own flag value of type T, is bound to.
	value T
	flag  pflag.Value
}

// PtrVar defines a flag that sets *p, as fs.StringVar, fs.BoolVar, fs.IntVar, fs.Int64Var
// and fs.Float64Var define one that sets a value field.
func PtrVar[T PtrValue](fs *pflag.FlagSet, p **T, name, usage string) {
	v := &Ptr[T]{p: p}
	v.flag = pflagValue(&v.value)
	fs.Var(v, name, usage)
}

// IntPtrVar defines a flag that sets the int64 field *p as PtrVar does, with the type of
// pflag's int flag, for a field that the classic SDK holds in an int: its help and type
// are then the classic flag's. The CLI is built only for 64-bit platforms, where an int
// parses as an int64 does.
func IntPtrVar(fs *pflag.FlagSet, p **int64, name, usage string) {
	v := &Ptr[int64]{p: p}
	v.flag = pflagValue(&v.value)
	fs.Var(intPtr{v}, name, usage)
}

// intPtr is the flag of IntPtrVar.
type intPtr struct {
	*Ptr[int64]
}

func (intPtr) Type() string {
	return "int"
}

// pflagValue returns pflag's own flag value of type T, bound to p.
func pflagValue[T PtrValue](p *T) pflag.Value {
	// pflag doesn't export its value types, so its flag is defined on a scratch flag set.
	fs := pflag.NewFlagSet("", pflag.ContinueOnError)
	switch p := any(p).(type) {
	case *string:
		fs.StringVar(p, "value", *p, "")
	case *bool:
		fs.BoolVar(p, "value", *p, "")
	case *int:
		fs.IntVar(p, "value", *p, "")
	case *int64:
		fs.Int64Var(p, "value", *p, "")
	case *float64:
		fs.Float64Var(p, "value", *p, "")
	}
	return fs.Lookup("value").Value
}

func (v *Ptr[T]) String() string {
	// Read the field each time, as the classic flag does, since --json can set it too.
	var zero T
	v.value = zero
	if *v.p != nil {
		v.value = **v.p
	}
	return v.flag.String()
}

func (v *Ptr[T]) Set(s string) error {
	if err := v.flag.Set(s); err != nil {
		return err
	}
	var zero T
	if v.value == zero {
		*v.p = nil
		return nil
	}
	// A copy, so that the field doesn't change with the next Set or String.
	value := v.value
	*v.p = &value
	return nil
}

// IsBoolFlag reports whether the flag needs no value, as for a bool, which pflag's help
// shows and which lets pflag set the flag's NoOptDefVal.
func (v *Ptr[T]) IsBoolFlag() bool {
	f, ok := v.flag.(interface{ IsBoolFlag() bool })
	return ok && f.IsBoolFlag()
}

func (v *Ptr[T]) Type() string {
	return v.flag.Type()
}
