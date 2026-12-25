package postgrescmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testCtx(t *testing.T) context.Context {
	return cmdio.MockDiscard(t.Context())
}

func TestIsRetryableConnectError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "dial error",
			err:  &net.OpError{Op: "dial", Err: errors.New("connection refused")},
			want: true,
		},
		{
			name: "non-dial net.OpError",
			err:  &net.OpError{Op: "read", Err: errors.New("oops")},
			want: false,
		},
		{
			name: "08006 connection failure",
			err:  &pgconn.PgError{Code: "08006", Message: "connection failure"},
			want: true,
		},
		{
			name: "08001 cannot establish",
			err:  &pgconn.PgError{Code: "08001", Message: "sqlclient unable to establish sqlconnection"},
			want: true,
		},
		{
			name: "57P03 cannot_connect_now",
			err:  &pgconn.PgError{Code: "57P03", Message: "the database system is starting up"},
			want: true,
		},
		{
			name: "XX000 compute node not ready",
			err:  &pgconn.PgError{Severity: "ERROR", Code: "XX000", Message: "Couldn't connect to compute node"},
			want: true,
		},
		{
			name: "XX000 compute node not ready with trailing detail",
			err:  &pgconn.PgError{Code: "XX000", Message: "Couldn't connect to compute node: timed out"},
			want: true,
		},
		{
			name: "XX000 other internal error not retryable",
			err:  &pgconn.PgError{Code: "XX000", Message: "internal error"},
			want: false,
		},
		{
			name: "connection closed during startup message",
			err:  fmt.Errorf("failed to receive message: %w", io.ErrUnexpectedEOF),
			want: true,
		},
		{
			name: "connection closed during TLS handshake",
			err:  fmt.Errorf("tls error: %w", io.EOF),
			want: true,
		},
		{
			name: "57P01 admin shutdown not retryable",
			err:  &pgconn.PgError{Code: "57P01"},
			want: false,
		},
		{
			name: "57014 query_canceled not retryable",
			err:  &pgconn.PgError{Code: "57014"},
			want: false,
		},
		{
			name: "28000 invalid auth",
			err:  &pgconn.PgError{Code: "28000", Message: "invalid authorization specification"},
			want: false,
		},
		{
			name: "28P01 invalid password",
			err:  &pgconn.PgError{Code: "28P01", Message: "invalid password"},
			want: false,
		},
		{
			name: "42501 insufficient privilege",
			err:  &pgconn.PgError{Code: "42501", Message: "permission denied"},
			want: false,
		},
		{
			name: "context canceled",
			err:  context.Canceled,
			want: false,
		},
		{
			name: "context deadline exceeded",
			err:  context.DeadlineExceeded,
			want: false,
		},
		{
			name: "nil error never retryable",
			err:  nil,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isRetryableConnectError(tc.err))
		})
	}
}

func TestConnectWithRetry_RespectsMaxAttempts(t *testing.T) {
	ctx := testCtx(t)
	calls := 0
	dialErr := &pgconn.PgError{Code: "08006"}
	dial := func(ctx context.Context, cfg *pgx.ConnConfig) (*pgx.Conn, error) {
		calls++
		return nil, dialErr
	}
	cfg := &pgx.ConnConfig{}
	rc := retryConfig{MaxAttempts: 3, InitialDelay: 0, MaxDelay: 0}

	_, err := connectWithRetry(ctx, cfg, rc, dial)
	require.Error(t, err)
	assert.Equal(t, 3, calls, "expected 3 attempts (1 initial + 2 retries)")
}

func TestConnectWithRetry_RecoversFromComputeNodeNotReady(t *testing.T) {
	ctx := testCtx(t)
	calls := 0
	// pgx wraps startup errors in *pgconn.ConnectError; fmt.Errorf stands in
	// for it, since any wrap that unwraps to the PgError takes the same path.
	notReady := fmt.Errorf("failed to connect: %w", &pgconn.PgError{Code: "XX000", Message: "Couldn't connect to compute node"})
	conn := &pgx.Conn{}
	dial := func(ctx context.Context, cfg *pgx.ConnConfig) (*pgx.Conn, error) {
		calls++
		if calls == 1 {
			return nil, notReady
		}
		return conn, nil
	}
	rc := retryConfig{MaxAttempts: 3, InitialDelay: 0, MaxDelay: 0}

	got, err := connectWithRetry(ctx, &pgx.ConnConfig{}, rc, dial)
	require.NoError(t, err)
	assert.Same(t, conn, got)
	assert.Equal(t, 2, calls)
}

// A server that accepts and closes the connection makes pgx fail the
// handshake with EOF; this goes through pgx so the real error chain is tested.
func TestIsRetryableConnectError_ServerClosesDuringHandshake(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			// Read the SSLRequest so the close is seen as EOF, not a reset.
			_, _ = c.Read(make([]byte, 8))
			c.Close()
		}
	}()

	addr := ln.Addr().(*net.TCPAddr)
	cfg, err := buildPgxConfig(connectConfig{
		Host:           addr.IP.String(),
		Port:           addr.Port,
		Username:       "u",
		Password:       "p",
		Database:       "db",
		ConnectTimeout: 5 * time.Second,
	})
	require.NoError(t, err)

	_, err = pgx.ConnectConfig(t.Context(), cfg)
	require.Error(t, err)
	assert.True(t, isRetryableConnectError(err), "error: %v", err)
}

func TestConnectWithRetry_StopsOnNonRetryable(t *testing.T) {
	ctx := testCtx(t)
	calls := 0
	authErr := &pgconn.PgError{Code: "28P01"}
	dial := func(ctx context.Context, cfg *pgx.ConnConfig) (*pgx.Conn, error) {
		calls++
		return nil, authErr
	}
	cfg := &pgx.ConnConfig{}
	rc := retryConfig{MaxAttempts: 3, InitialDelay: 0}

	_, err := connectWithRetry(ctx, cfg, rc, dial)
	require.Error(t, err)
	assert.Equal(t, 1, calls, "auth errors should not retry")
}

func TestBuildPgxConfig(t *testing.T) {
	cfg, err := buildPgxConfig(connectConfig{
		Host:           "host.example.com",
		Port:           5432,
		Username:       "user",
		Password:       "secret",
		Database:       "db",
		ConnectTimeout: 30 * time.Second,
	})
	require.NoError(t, err)
	assert.Equal(t, "host.example.com", cfg.Host)
	assert.Equal(t, uint16(5432), cfg.Port)
	assert.Equal(t, "user", cfg.User)
	assert.Equal(t, "secret", cfg.Password)
	assert.Equal(t, "db", cfg.Database)
	assert.Equal(t, 30*time.Second, cfg.ConnectTimeout)

	// sslmode=require must produce a non-nil TLSConfig for the real host.
	// Connecting in plaintext makes Lakebase reject the pgwire startup with
	// "Invalid protocol version: 196608".
	require.NotNil(t, cfg.TLSConfig, "TLSConfig must be set for sslmode=require")
	assert.Equal(t, "host.example.com", cfg.TLSConfig.ServerName)
}
