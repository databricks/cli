package httptransport

import "strings"

// IsStreamError reports whether err is an HTTP/2 stream reset, e.g.
// "stream error: stream ID 1; INTERNAL_ERROR; received from peer". It may come
// before the response or while reading the body. net/http bundles its http2
// types unexported, so the message of http2StreamError is the only signal.
func IsStreamError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "stream error: stream ID ")
}
