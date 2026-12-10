package dms

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/apierr"
)

// maxFailures caps the failed calls a deploy reports.
const maxFailures = 20

// Failures collects failed deployment history calls for deploy telemetry, one entry per call.
// Safe for concurrent use. A nil *Failures records nothing.
type Failures struct {
	mu      sync.Mutex
	entries []protos.DeploymentHistoryError
}

// Record adds a failed call. Once the list is full, a per-resource upload is dropped, while any
// other call replaces the latest upload: those happen about once per deploy and say more.
func (f *Failures) Record(op protos.DeploymentHistoryOperation, err error, fatal bool) {
	if f == nil || err == nil {
		return
	}
	entry := newFailure(op, err, fatal)

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.entries) >= maxFailures {
		if op == protos.DeploymentHistoryOperationRecordOperation {
			return
		}
		i := lastUpload(f.entries)
		if i < 0 {
			return
		}
		f.entries = slices.Delete(f.entries, i, i+1)
	}
	f.entries = append(f.entries, entry)
}

func lastUpload(entries []protos.DeploymentHistoryError) int {
	for i, e := range slices.Backward(entries) {
		if e.Operation == protos.DeploymentHistoryOperationRecordOperation {
			return i
		}
	}
	return -1
}

// Entries returns the recorded failures in the order they happened.
func (f *Failures) Entries() []protos.DeploymentHistoryError {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.entries)
}

func newFailure(op protos.DeploymentHistoryOperation, err error, fatal bool) protos.DeploymentHistoryError {
	entry := protos.DeploymentHistoryError{
		Operation:    op,
		Fatal:        fatal,
		ErrorMessage: err.Error(),
	}
	apiErr, isAPIErr := errors.AsType[*apierr.APIError](err)
	switch {
	case isAPIErr:
		entry.ErrorCode = protos.DeploymentHistoryErrorCodeOtherAPI
		if code := protos.DeploymentHistoryErrorCode(apiErr.ErrorCode); slices.Contains(protos.DeploymentHistoryAPIErrorCodes, code) {
			entry.ErrorCode = code
		}
		entry.HTTPStatus = int32(apiErr.StatusCode)
		// The service's own message, without the context the CLI wrapped around it.
		entry.ErrorMessage = apiErr.Message
	case errors.Is(err, context.DeadlineExceeded):
		entry.ErrorCode = protos.DeploymentHistoryErrorCodeTimeout
	case errors.Is(err, context.Canceled):
		entry.ErrorCode = protos.DeploymentHistoryErrorCodeCanceled
	case isTransportError(err):
		entry.ErrorCode = protos.DeploymentHistoryErrorCodeTransport
	default:
		entry.ErrorCode = protos.DeploymentHistoryErrorCodeClient
	}
	return entry
}

func isTransportError(err error) bool {
	_, isURLErr := errors.AsType[*url.Error](err)
	_, isNetErr := errors.AsType[net.Error](err)
	return isURLErr || isNetErr || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}
