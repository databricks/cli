package filer

import (
	"errors"
	"net/url"
	"strings"
)

// redactURLQuery returns err with the query of the URL it reports, if it wraps
// a *url.Error, replaced. A files/v2 transfer request that fails without an
// answer reports its URL, and a presigned URL's query is its signature: it
// must not reach the terminal or a CI log.
func redactURLQuery(err error) error {
	uerr, ok := errors.AsType[*url.Error](err)
	if !ok {
		return err
	}
	u, perr := url.Parse(uerr.URL)
	if perr != nil || u.RawQuery == "" {
		return err
	}
	return redactedError{err: err, msg: strings.ReplaceAll(err.Error(), u.RawQuery, "<redacted>")}
}

// redactedError is err with a message that leaves out a secret.
type redactedError struct {
	err error
	msg string
}

func (e redactedError) Error() string { return e.msg }
func (e redactedError) Unwrap() error { return e.err }
