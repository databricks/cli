package logdiag

// FollowOnError is an error that only repeats a failure already logged as another diagnostic,
// such as a resource skipped because its dependency failed. Result classification skips it.
type FollowOnError struct {
	Err error
}

func (e FollowOnError) Error() string {
	return e.Err.Error()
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
