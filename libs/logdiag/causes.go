package logdiag

// FollowOnError is an error that only repeats a failure already logged as another diagnostic,
// such as a resource skipped because its dependency failed. Result classification skips it.
type FollowOnError struct {
	Err error
}

func (e FollowOnError) Error() string {
	return e.Err.Error()
}

// UserError is an error the customer must fix, even when it wraps a service error, such as a 504
// from a create that the bundle then refuses to use because a same-named resource exists. Result
// classification reports it as USER before it looks at the wrapped error.
type UserError struct {
	Err error
}

func (e UserError) Error() string {
	return e.Err.Error()
}

// Unwrap keeps the wrapped error's details reachable for the rendered error output.
func (e UserError) Unwrap() error {
	return e.Err
}

// CausesError is an error that stands for several logged diagnostics, so it carries all their
// causes. It has no Unwrap, so the error chain and the rendered text show only the error itself.
type CausesError struct {
	Err    error
	Causes []error
}

func (e CausesError) Error() string {
	return e.Err.Error()
}
