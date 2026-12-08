package httptransport

// For transport_retry_test.go, which is in an external test package because it imports
// libs/retry, which imports this package.
var (
	NewHealthCheckedTransport = newHealthCheckedTransport
	SetupDeadConnection       = setupDeadConnection
)

// Accepted returns the number of connections the proxy accepted.
func (p *blackholeProxy) Accepted() int32 {
	return p.accepted.Load()
}
