package root

// InvariantError marks an error as a defect of the CLI itself, as opposed to a
// failure of the user's input, configuration or workspace. Coding agents are
// pointed at `databricks feedback` for it. Wrap an error only where the CLI
// can establish that it broke its own invariant; leave any other error as is.
type InvariantError struct {
	Err error
}

func (e *InvariantError) Error() string { return e.Err.Error() }

func (e *InvariantError) Unwrap() error { return e.Err }
