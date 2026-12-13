package testserver

import (
	"net/http"
	"net/url"
	"strconv"
)

// tokenPage is the page of a list of n items that query asks for, in the style of the APIs
// that page with a page token: the page size is in sizeParam (defaultSize when absent), and
// the token, page_token, is the index of the page's first item. It returns the page's bounds
// and the next page's token, empty on the last page, or the response to an invalid token.
func tokenPage(query url.Values, n int, sizeParam string, defaultSize int) (start, end int, next string, bad *Response) {
	size := defaultSize
	if v, err := strconv.Atoi(query.Get(sizeParam)); err == nil && v > 0 {
		size = v
	}
	if token := query.Get("page_token"); token != "" {
		v, err := strconv.Atoi(token)
		if err != nil || v < 0 {
			return 0, 0, "", &Response{StatusCode: http.StatusBadRequest, Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "invalid page_token",
			}}
		}
		start = v
	}
	start = min(start, n)
	end = min(start+size, n)
	if end < n {
		next = strconv.Itoa(end)
	}
	return start, end, next, nil
}

// unsupportedParam answers a list request that sets a parameter the test server does not
// implement, rather than answering as if it did.
func unsupportedParam(query url.Values, what string, params ...string) *Response {
	for _, p := range params {
		if query.Get(p) != "" {
			return &Response{StatusCode: http.StatusBadRequest, Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "the test server does not support " + p + " when listing " + what,
			}}
		}
	}
	return nil
}
