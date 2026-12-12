package diag

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/databricks/cli/libs/safeerr"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
)

// apiError builds an SDK error whose message carries user data, the way a real
// one does.
func apiError(code string, status int) error {
	return &apierr.APIError{
		ErrorCode:  code,
		StatusCode: status,
		Message:    "User alice@example.com cannot access /Workspace/Users/alice@example.com/job",
	}
}

func TestSafeAPIErrorDescription(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "not an api error",
			err:  errors.New("boom"),
			want: "",
		},
		{
			name: "code and status",
			err:  apiError("PERMISSION_DENIED", http.StatusForbidden),
			want: "403 PERMISSION_DENIED",
		},
		{
			name: "code only",
			err:  apiError("RESOURCE_DOES_NOT_EXIST", 0),
			want: "RESOURCE_DOES_NOT_EXIST",
		},
		{
			name: "status only",
			err:  apiError("", http.StatusInternalServerError),
			want: "500",
		},
		{
			name: "nothing safe",
			err:  apiError("", 0),
			want: "",
		},
		{
			name: "wrapped",
			err:  fmt.Errorf("deploying: %w", apiError("RESOURCE_EXHAUSTED", 429)),
			want: "429 RESOURCE_EXHAUSTED",
		},

		// Any service can set the code, so one outside the canonical set is
		// dropped, even when it looks like an enum member.
		{
			name: "code outside the canonical set",
			err:  apiError("MY_SECRET_JOB", 404),
			want: "404",
		},
		{
			name: "code with a path",
			err:  apiError("cannot find /Workspace/Users/a@b.com/x", 404),
			want: "404",
		},
		{
			name: "code with a quoted name",
			err:  apiError(`job "Q4 forecast" missing`, 404),
			want: "404",
		},
		{
			name: "code lowercase",
			err:  apiError("permission_denied", 403),
			want: "403",
		},
		{
			name: "code with a dot",
			err:  apiError("PERMISSION.DENIED", 403),
			want: "403",
		},
		{
			name: "code with a space",
			err:  apiError("PERMISSION DENIED", 403),
			want: "403",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SafeAPIErrorDescription(tt.err))
		})
	}
}

// standInErr models a typed CLI error with user data in the
// message, a PII-free classification as its stand-in.
type standInErr struct{}

func (standInErr) Error() string      { return "access denied: /Workspace/Users/a@b.com/x" }
func (standInErr) SafeString() string { return "access denied" }

// TestSafeErrorUsesStandInWithoutSafeerr covers the call sites not raised
// through safeerr, which is most of them: a typed error still describes itself.
func TestSafeErrorUsesStandInWithoutSafeerr(t *testing.T) {
	assert.Equal(t, "access denied", SafeError(standInErr{}))

	// Wrapped by a safeerr template, the stand-in fills the %w.
	err := safeerr.Errorf("pushing state: %w", standInErr{})
	assert.Equal(t, "pushing state: access denied", SafeError(err))

	// With an API error further down the chain, its status and code follow.
	err = safeerr.Errorf("pushing state: %w: %w", standInErr{}, apiError("PERMISSION_DENIED", 403))
	assert.Equal(t, "pushing state: access denied: %w [403 PERMISSION_DENIED]", SafeError(err))

	// A stand-in never displaces a real template.
	assert.Equal(t, "cannot update %s: %w",
		SafeError(safeerr.Errorf("cannot update %s: %w", "resources.jobs.x", errors.New("boom"))))
}

func TestSafeError(t *testing.T) {
	api := apiError("PERMISSION_DENIED", http.StatusForbidden)

	assert.Empty(t, SafeError(errors.New("boom")))
	assert.Equal(t, "[403 PERMISSION_DENIED]", SafeError(fmt.Errorf("deploying x: %w", api)))
	assert.Equal(t, "cannot create %s: %w [403 PERMISSION_DENIED]",
		SafeError(safeerr.Errorf("cannot create %s: %w", "resources.jobs.x", api)))
}

func TestDiagnosticSafe(t *testing.T) {
	d := Errorf("no value for variable %s", "my_secret")[0]
	assert.Equal(t, "no value for variable my_secret", d.Summary)
	assert.Equal(t, "no value for variable %s", d.Safe)

	d = Errorf("unknown resource type %s", safeerr.Safe("jobs"))[0]
	assert.Equal(t, "unknown resource type jobs", d.Summary)
	assert.Equal(t, "unknown resource type jobs", d.Safe)

	d = FromErr(safeerr.Errorf("cannot create %s: %w", "resources.jobs.x", apiError("INVALID_PARAMETER_VALUE", 400)))[0]
	assert.Equal(t, "cannot create %s: %w [400 INVALID_PARAMETER_VALUE]", d.Safe)
}
