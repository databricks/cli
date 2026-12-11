package diag

import (
	"errors"
	"fmt"

	"github.com/databricks/cli/libs/safeerr"
	"github.com/databricks/cli/libs/structs/structpath"
)

type Diagnostic struct {
	Severity Severity

	// Summary is a short description of the diagnostic.
	// This is expected to be a single line and always present.
	Summary string

	// Detail is a longer description of the diagnostic.
	// This may be multiple lines and may be nil.
	Detail string

	// Locations are the source code locations associated with the diagnostic message.
	// It may be empty if there are no associated locations.
	Locations []Location

	// Paths are paths to the values in the configuration tree that the diagnostic is associated with.
	// It may be nil if there are no associated paths.
	Paths []*structpath.PathNode

	// A diagnostic ID. Only used for select diagnostic messages.
	ID ID

	// Safe is Summary without user data, reported to telemetry (see SafeError).
	// Errorf and FromErr set it; it is empty when nothing safe is known.
	Safe string
}

// Errorf creates a new error diagnostic.
// The format string is kept in Safe with its arguments left as verbs, unless an
// argument is marked with safeerr.Safe or is a safeerr.SafeStringer.
func Errorf(format string, args ...any) Diagnostics {
	msg := safeerr.Sprintf(format, args...)
	return []Diagnostic{
		{
			Severity: Error,
			Summary:  msg.String(),
			Safe:     msg.SafeString(),
		},
	}
}

// FromErr returns a new error diagnostic from the specified error, if any.
func FromErr(err error) Diagnostics {
	if err == nil {
		return nil
	}
	return []Diagnostic{
		{
			Severity: Error,
			Summary:  FormatAPIErrorSummary(err),
			Detail:   FormatAPIErrorDetails(err),
			Safe:     SafeError(err),
		},
	}
}

// SafeError returns a description of err that carries no user data, for
// telemetry: its libs/safeerr template, then the status and code of the API
// error in its chain in brackets. Either half may be missing: an error not
// raised through safeerr has no template, and most errors wrap no API error.
func SafeError(err error) string {
	template := safeerr.SafeError(err)
	apiDescription := SafeAPIErrorDescription(err)

	switch {
	case apiDescription == "":
		return template
	case template == "":
		return "[" + apiDescription + "]"
	default:
		return template + " [" + apiDescription + "]"
	}
}

// FromErr returns a new warning diagnostic from the specified error, if any.
func WarningFromErr(err error) Diagnostics {
	if err == nil {
		return nil
	}
	return []Diagnostic{
		{
			Severity: Warning,
			Summary:  err.Error(),
		},
	}
}

// Warningf creates a new warning diagnostic.
func Warningf(format string, args ...any) Diagnostics {
	return []Diagnostic{
		{
			Severity: Warning,
			Summary:  fmt.Sprintf(format, args...),
		},
	}
}

// Recommendationf creates a new recommendation diagnostic.
func Recommendationf(format string, args ...any) Diagnostics {
	return []Diagnostic{
		{
			Severity: Recommendation,
			Summary:  fmt.Sprintf(format, args...),
		},
	}
}

// Diagnostics holds zero or more instances of [Diagnostic].
type Diagnostics []Diagnostic

// Append adds a new diagnostic to the end of the list.
func (ds Diagnostics) Append(d Diagnostic) Diagnostics {
	return append(ds, d)
}

// Extend adds all diagnostics from another list to the end of the list.
func (ds Diagnostics) Extend(other Diagnostics) Diagnostics {
	return append(ds, other...)
}

// HasError returns true if any of the diagnostics are errors.
func (ds Diagnostics) HasError() bool {
	for _, d := range ds {
		if d.Severity == Error {
			return true
		}
	}
	return false
}

// Return first error in the set of diagnostics.
func (ds Diagnostics) Error() error {
	for _, d := range ds {
		if d.Severity == Error {
			message := d.Detail
			if message == "" {
				message = d.Summary
			}
			if d.ID != "" {
				message = string(d.ID) + ": " + message
			}
			return errors.New(message)
		}
	}
	return nil
}

// Filter returns a new list of diagnostics that match the specified severity.
func (ds Diagnostics) Filter(severity Severity) Diagnostics {
	var out Diagnostics
	for _, d := range ds {
		if d.Severity == severity {
			out = append(out, d)
		}
	}
	return out
}
