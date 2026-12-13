package bundle

import (
	"context"
	"net/http"
)

type UserFingerprint struct {
	Host       string `json:"host"`
	AuthHeader string `json:"auth_header"`

	// FakeWorkspace is the fake's directory in fake workspace mode. A fake has the host of the
	// workspace it stands in for, so without it real and fake entries would differ only by token.
	FakeWorkspace string `json:"fake_workspace,omitempty"`
}

func (f *UserFingerprint) IsEmpty() bool {
	return f.Host == "" && f.AuthHeader == ""
}

func (b *Bundle) GetUserFingerprint(ctx context.Context) UserFingerprint {
	f := UserFingerprint{
		Host:       b.WorkspaceClient(ctx).Config.Host,
		AuthHeader: b.getAuthorizationHeader(ctx),
	}
	if b.fakeWorkspace != nil {
		f.FakeWorkspace = b.fakeWorkspace.Dir()
	}
	return f
}

// getAuthorizationHeader extracts the Authorization header from the workspace client configuration.
// If it fails to authenticate, it returns an empty string.
func (b *Bundle) getAuthorizationHeader(ctx context.Context) string {
	// Create a dummy request to extract the Authorization header
	req := &http.Request{Header: http.Header{}}
	if err := b.WorkspaceClient(ctx).Config.Authenticate(req); err != nil {
		return ""
	}

	return req.Header.Get("Authorization")
}
