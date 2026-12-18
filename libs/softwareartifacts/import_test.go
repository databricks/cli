package softwareartifacts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/environment"
	"github.com/databricks/databricks-sdk-go/config"
	sdkauth "github.com/databricks/databricks-sdk-go/config/experimental/auth"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/partial"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

const darToken = "dar-token"

// signature stands for the signed query of a storage URL, which errors must never print.
const signature = "secret-signature"

var testNames = names{catalog: "main", schema: "training", artifact: "cuda", tag: "13.4.1"}

func TestCheckAuthTypeAllowsDatabricksOAuth(t *testing.T) {
	for _, authType := range []string{"databricks-cli", "oauth-m2m", "github-oidc", "azure-devops-oidc", "env-oidc", "file-oidc"} {
		t.Run(authType, func(t *testing.T) {
			assert.NoError(t, checkAuthType(authType))
		})
	}
}

func TestImportRejectsOtherAuthTypesBeforePromptsAndRequests(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	for _, authType := range []string{"pat", "basic", "azure-cli", "google-id", "metadata-service"} {
		t.Run(authType, func(t *testing.T) {
			var stderr bytes.Buffer
			answers := strings.NewReader(server.Listener.Addr().String() + "/team/trainer:1.4\nmain\ntraining\n\n\n")
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(answers, io.Discard, &stderr, cmdio.TestOptions{PromptSupported: true}))
			w := &databricks.WorkspaceClient{Config: &config.Config{Host: server.URL, AuthType: authType}}
			_, err := Import(ctx, w, Options{})
			assert.EqualError(t, err, `auth type "`+authType+`" is not supported: Databricks Artifact Registry requires OAuth. Run databricks auth login, or use OAuth M2M with DATABRICKS_CLIENT_ID and DATABRICKS_CLIENT_SECRET`)
			assert.Empty(t, stderr.String())
		})
	}
	assert.Zero(t, requests.Load())
}

func TestRegistryHost(t *testing.T) {
	workspaceID := strconv.Itoa(testserver.TestWorkspaceID)
	for _, tt := range []struct {
		name    string
		summary any
		want    string
		wantErr string
	}{
		{
			name:    "metastore region",
			summary: catalog.GetMetastoreSummaryResponse{Region: "us-west-2"},
			want:    workspaceID + ".container.us-west-2.localhost",
		},
		{
			name: "no metastore",
			summary: testserver.Response{
				StatusCode: http.StatusNotFound,
				Body:       map[string]string{"error_code": "METASTORE_DOES_NOT_EXIST", "message": "No metastore assigned for the current workspace."},
			},
			wantErr: "the workspace has no Unity Catalog metastore, which Databricks Artifact Registry requires",
		},
		{
			name:    "no region",
			summary: catalog.GetMetastoreSummaryResponse{},
			wantErr: "metastore summary did not include a region",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testutil.CleanupEnvironment(t)
			server := testserver.New(t)
			server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
				return testserver.Response{Headers: http.Header{"X-Databricks-Org-Id": {workspaceID}}, Body: map[string]any{}}
			})
			server.Handle("GET", "/api/2.1/unity-catalog/metastore_summary", func(testserver.Request) any {
				return tt.summary
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
			require.NoError(t, err)

			got, err := registryHost(t.Context(), w)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDARKeychainGivesTokenOnlyToDARHost(t *testing.T) {
	const host = "123.container.us-west-2.cloud.databricks.com"
	var calls atomic.Int32
	keychain := darKeychain{host: host, tokens: sdkauth.TokenSourceFn(func(context.Context) (*oauth2.Token, error) {
		return &oauth2.Token{AccessToken: "token-" + strconv.Itoa(int(calls.Add(1)))}, nil
	})}

	for _, ref := range []string{"ghcr.io/acme/trainer:1.4", "456.container.us-west-2.cloud.databricks.com/main.training.trainer:1.4"} {
		got, err := keychain.Resolve(parseReference(t, ref).Context())
		require.NoError(t, err)
		assert.Equal(t, authn.Anonymous, got, ref)
	}

	dar, err := keychain.Resolve(parseReference(t, host+"/main.training.trainer:1.4").Context())
	require.NoError(t, err)
	for _, want := range []string{"token-1", "token-2"} {
		got, err := authn.Authorization(t.Context(), dar)
		require.NoError(t, err)
		assert.Equal(t, &authn.AuthConfig{Username: "oauthtoken", Password: want}, got)
	}
}

func TestPushKeepsDigest(t *testing.T) {
	isolateHome(t)
	img, err := random.Image(1024, 2)
	require.NoError(t, err)
	index, err := random.Index(1024, 2, 2)
	require.NoError(t, err)

	for _, tt := range []struct {
		name   string
		source remote.Taggable
	}{
		{
			name:   "image",
			source: img,
		},
		{
			name:   "index",
			source: index,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := newTestRegistry(t, nil)
			dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
			srcRef := parseReference(t, src.host+"/nvidia/cuda:13.4.1")
			require.NoError(t, remote.Push(srcRef, tt.source))
			want, err := partial.Digest(tt.source)
			require.NoError(t, err)

			got, err := push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: dar.host, tokens: staticTokens(darToken)}, nil, progressInterval)
			require.NoError(t, err)

			registryImage := dar.host + "/main.training.cuda:13.4.1"
			gotJSON, err := json.Marshal(got)
			require.NoError(t, err)
			assert.JSONEq(t, fmt.Sprintf(`{"name": "software-artifacts/main.training.cuda", "unity_catalog_image": "main.training.cuda:13.4.1", "registry_image": %q, "digest": %q}`, registryImage, want), string(gotJSON))

			darRef := parseReference(t, registryImage)
			written, err := remote.Get(darRef, darAuth())
			require.NoError(t, err)
			assert.Equal(t, want, written.Digest)
			if idx, ok := tt.source.(v1.ImageIndex); ok {
				manifest, err := idx.IndexManifest()
				require.NoError(t, err)
				for _, child := range manifest.Manifests {
					_, err := remote.Head(darRef.Context().Digest(child.Digest.String()), darAuth())
					assert.NoError(t, err)
				}
			}
		})
	}
}

func TestPushOverwritesExistingTag(t *testing.T) {
	isolateHome(t)
	src := newTestRegistry(t, nil)
	dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
	darRef := parseReference(t, dar.host+"/main.training.cuda:13.4.1")
	old, err := random.Image(1024, 1)
	require.NoError(t, err)
	require.NoError(t, remote.Push(darRef, old, darAuth()))
	img, err := random.Image(1024, 1)
	require.NoError(t, err)
	srcRef := parseReference(t, src.host+"/nvidia/cuda:13.4.1")
	require.NoError(t, remote.Push(srcRef, img))

	_, err = push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: dar.host, tokens: staticTokens(darToken)}, nil, progressInterval)
	require.NoError(t, err)

	want, err := img.Digest()
	require.NoError(t, err)
	got, err := remote.Head(darRef, darAuth())
	require.NoError(t, err)
	assert.Equal(t, want, got.Digest)
}

func TestPushGetsTokenForEachRequest(t *testing.T) {
	isolateHome(t)
	src := newTestRegistry(t, nil)
	dar := newTestRegistry(t, acceptBasic("oauthtoken", "token-1", "token-2"))
	img, err := random.Image(1024, 3)
	require.NoError(t, err)
	srcRef := parseReference(t, src.host+"/nvidia/cuda:13.4.1")
	require.NoError(t, remote.Push(srcRef, img))

	var calls atomic.Int32
	// The token changes after two requests, before the copy writes its manifest.
	tokens := sdkauth.TokenSourceFn(func(context.Context) (*oauth2.Token, error) {
		if calls.Add(1) <= 2 {
			return &oauth2.Token{AccessToken: "token-1"}, nil
		}
		return &oauth2.Token{AccessToken: "token-2"}, nil
	})
	_, err = push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: dar.host, tokens: tokens}, nil, progressInterval)
	require.NoError(t, err)

	assert.Contains(t, dar.authorizations(dar.host, ""), basicAuthorization("oauthtoken", "token-1"))
	assert.Equal(t, []string{basicAuthorization("oauthtoken", "token-2")}, dar.authorizations(dar.host, http.MethodPut+" /v2/main.training.cuda/manifests/"))
}

func TestPushReadsSourceCredentialsFromDockerConfig(t *testing.T) {
	// A source on another host can be the DAR of another workspace, whose credentials also use the oauthtoken username.
	for _, username := range []string{"reader", "oauthtoken"} {
		t.Run(username, func(t *testing.T) {
			home := isolateHome(t)
			src := newTestRegistry(t, acceptBasic(username, "source-secret"))
			dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
			img, err := random.Image(1024, 1)
			require.NoError(t, err)
			srcRef := parseReference(t, src.host+"/nvidia/cuda:13.4.1")
			require.NoError(t, remote.Push(srcRef, img, remote.WithAuth(&authn.Basic{Username: username, Password: "source-secret"})))

			dockerConfig := filepath.Join(home, ".docker", "config.json")
			auth := base64.StdEncoding.EncodeToString([]byte(username + ":source-secret"))
			require.NoError(t, os.WriteFile(dockerConfig, []byte(`{"auths": {"`+src.host+`": {"auth": "`+auth+`"}}}`), 0o600))
			databricksConfig := filepath.Join(home, ".databrickscfg")
			require.NoError(t, os.WriteFile(databricksConfig, []byte("[DEFAULT]\nhost = https://workspace.test\n"), 0o600))
			dockerConfigBefore, err := os.ReadFile(dockerConfig)
			require.NoError(t, err)
			databricksConfigBefore, err := os.ReadFile(databricksConfig)
			require.NoError(t, err)

			_, err = push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: dar.host, tokens: staticTokens(darToken)}, nil, progressInterval)
			require.NoError(t, err)

			dockerConfigAfter, err := os.ReadFile(dockerConfig)
			require.NoError(t, err)
			assert.Equal(t, dockerConfigBefore, dockerConfigAfter)
			databricksConfigAfter, err := os.ReadFile(databricksConfig)
			require.NoError(t, err)
			assert.Equal(t, databricksConfigBefore, databricksConfigAfter)
		})
	}
}

func TestPushSendsTokenOnlyToDARHost(t *testing.T) {
	isolateHome(t)
	src := newTestRegistry(t, nil)
	dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
	index, err := random.Index(1024, 2, 2)
	require.NoError(t, err)
	srcRef := parseReference(t, src.host+"/nvidia/cuda:13.4.1")
	require.NoError(t, remote.Push(srcRef, index))

	_, err = push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: dar.host, tokens: staticTokens(darToken)}, nil, progressInterval)
	require.NoError(t, err)

	token := basicAuthorization("oauthtoken", darToken)
	assert.Contains(t, dar.authorizations(dar.host, ""), token)
	for _, got := range [][]string{
		src.authorizations(src.host, ""),
		src.authorizations(src.blobHost, ""),
		dar.authorizations(dar.blobHost, ""),
	} {
		assert.NotEmpty(t, got)
		assert.NotContains(t, got, token)
	}
}

func TestPushErrors(t *testing.T) {
	const limitsURL = "https://docs.databricks.com/aws/en/artifact-registry/index.md#limitations"
	const limitsLink = "If the registry rejected the image for its size, see the Databricks Artifact Registry image limits: " + limitsURL
	const accessError = `the identity of profile "dev" has no access to schema main.training in Databricks Artifact Registry: `
	for _, tt := range []struct {
		name       string
		newDAR     func(*testing.T) string
		wantStatus int
		wantAccess bool
	}{
		{
			name:       "401 from DAR",
			newDAR:     func(t *testing.T) string { return newTestRegistry(t, acceptBasic("oauthtoken", "another-token")).host },
			wantStatus: http.StatusUnauthorized,
			wantAccess: true,
		},
		{
			name:       "403 from DAR",
			newDAR:     func(t *testing.T) string { return newRejectingRegistry(t, http.StatusForbidden) },
			wantStatus: http.StatusForbidden,
			wantAccess: true,
		},
		{
			name:       "413 from DAR",
			newDAR:     func(t *testing.T) string { return newRejectingRegistry(t, http.StatusRequestEntityTooLarge) },
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name: "403 from a storage host",
			newDAR: func(t *testing.T) string {
				darHost, _ := newStorageRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusForbidden)
				})
				return darHost
			},
			wantStatus: http.StatusForbidden,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			srcRef := newSourceImage(t)
			darHost := tt.newDAR(t)

			_, err := push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{
				host:      darHost,
				tokens:    staticTokens(darToken),
				identity:  `profile "dev"`,
				limitsURL: limitsURL,
			}, nil, progressInterval)
			require.ErrorContains(t, err, "push image "+darHost+"/main.training.cuda:13.4.1: ")
			assert.NotContains(t, err.Error(), signature)
			transportErr, ok := errors.AsType[*transport.Error](err)
			require.True(t, ok)
			assert.Equal(t, tt.wantStatus, transportErr.StatusCode)
			if tt.wantAccess {
				assert.ErrorContains(t, err, "push image "+darHost+"/main.training.cuda:13.4.1: "+accessError)
				assert.NotContains(t, err.Error(), limitsLink)
				return
			}
			assert.ErrorContains(t, err, limitsLink)
			assert.NotContains(t, err.Error(), accessError)
		})
	}
}

func TestPushEndsWithTheCancelCause(t *testing.T) {
	const limitsURL = "https://docs.databricks.com/aws/en/artifact-registry/index.md#limitations"
	for _, tt := range []struct {
		name   string
		tokens func(cancel context.CancelCauseFunc) sdkauth.TokenSource
		newDAR func(t *testing.T, cancel context.CancelCauseFunc) string
	}{
		{
			// The test server speaks HTTP/1.1, whose canceled request reports the cause.
			name:   "cancel during an upload",
			tokens: func(context.CancelCauseFunc) sdkauth.TokenSource { return staticTokens(darToken) },
			newDAR: func(t *testing.T, cancel context.CancelCauseFunc) string {
				authorize := acceptBasic("oauthtoken", darToken)
				return newTestRegistry(t, func(req *http.Request) bool {
					if req.Method == http.MethodPatch {
						// The server sees that the client went away only after it reads the body.
						_, _ = io.Copy(io.Discard, req.Body)
						cancel(errors.New("interrupt signal received"))
						<-req.Context().Done()
					}
					return authorize(req)
				}).host
			},
		},
		{
			// A canceled HTTP/2 request, as to DAR, and a token source both fail with ctx.Err(), which does not say why.
			name: "a request that fails with context canceled",
			tokens: func(cancel context.CancelCauseFunc) sdkauth.TokenSource {
				return sdkauth.TokenSourceFn(func(ctx context.Context) (*oauth2.Token, error) {
					cancel(errors.New("interrupt signal received"))
					return nil, ctx.Err()
				})
			},
			newDAR: func(t *testing.T, _ context.CancelCauseFunc) string {
				return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host
			},
		},
		{
			name: "a request that fails at its deadline",
			tokens: func(cancel context.CancelCauseFunc) sdkauth.TokenSource {
				return sdkauth.TokenSourceFn(func(context.Context) (*oauth2.Token, error) {
					cancel(errors.New("interrupt signal received"))
					return nil, context.DeadlineExceeded
				})
			},
			newDAR: func(t *testing.T, _ context.CancelCauseFunc) string {
				return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			srcRef := newSourceImage(t)
			ctx, cancel := context.WithCancelCause(cmdio.MockDiscard(t.Context()))
			defer cancel(nil)
			darHost := tt.newDAR(t, cancel)

			_, err := push(ctx, srcRef, testNames, destination{host: darHost, tokens: tt.tokens(cancel), limitsURL: limitsURL}, nil, progressInterval)

			assert.EqualError(t, err, "push image "+darHost+"/main.training.cuda:13.4.1: interrupt signal received")
		})
	}
}

func TestPushKeepsARegistryErrorThatCameBeforeTheCancel(t *testing.T) {
	const limitsURL = "https://docs.databricks.com/aws/en/artifact-registry/index.md#limitations"
	isolateHome(t)
	ctx, cancel := context.WithCancelCause(cmdio.MockDiscard(t.Context()))
	defer cancel(nil)
	// The push uploads the config and two layers in parallel, under one group context. DAR answers one upload with
	// 413, holds one until the group cancels it, and accepts one, whose read of the source blob uses the import context.
	// That read cancels the import after the group stopped, so after the push has the 413 and before push returns.
	reading := make(chan struct{})
	startReading := sync.OnceFunc(func() { close(reading) })
	groupStopped := make(chan struct{})
	stopGroup := sync.OnceFunc(func() { close(groupStopped) })
	sourceRegistry := registry.New()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && strings.Contains(req.URL.Path, "/blobs/") {
			startReading()
			waitForClose(t, groupStopped, "the group did not cancel the held upload")
			cancel(errors.New("interrupt signal received"))
			waitForClose(t, req.Context().Done(), "the source read did not end")
			return
		}
		sourceRegistry.ServeHTTP(w, req)
	}))
	t.Cleanup(source.Close)
	img, err := random.Image(1024, 2)
	require.NoError(t, err)
	srcRef := parseReference(t, source.Listener.Addr().String()+"/"+localSource)
	require.NoError(t, remote.Push(srcRef, img))
	var uploads atomic.Int32
	darRegistry := registry.New()
	dar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/blobs/uploads/") {
			// A refused mount makes the push start the upload again without a mount.
			if req.URL.Query().Has("mount") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			switch uploads.Add(1) {
			case 2:
				waitForClose(t, req.Context().Done(), "the group did not cancel the held upload")
				stopGroup()
				return
			case 3:
				waitForClose(t, reading, "no source read started")
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
		}
		darRegistry.ServeHTTP(w, req)
	}))
	t.Cleanup(dar.Close)
	darHost := dar.Listener.Addr().String()
	n := testNames
	n.source = srcRef.String()

	_, err = push(ctx, srcRef, n, destination{host: darHost, tokens: staticTokens(darToken), limitsURL: limitsURL}, nil, progressInterval)

	require.Error(t, ctx.Err(), "the import was not canceled before push returned")
	transportErr, ok := errors.AsType[*transport.Error](err)
	require.True(t, ok, "error: %v", err)
	assert.Equal(t, http.StatusRequestEntityTooLarge, transportErr.StatusCode)
	assert.ErrorContains(t, err, "push image "+darHost+"/main.training.cuda:13.4.1: ")
	assert.ErrorContains(t, err, "If the registry rejected the image for its size, see the Databricks Artifact Registry image limits: "+limitsURL)
}

// waitForClose waits until ch closes, or fails the test after 10 seconds.
func waitForClose(t *testing.T, ch <-chan struct{}, failure string) {
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Error(failure)
	}
}

func TestPushRedactsSignedQueryWhenStorageClosesConnection(t *testing.T) {
	isolateHome(t)
	srcRef := newSourceImage(t)
	darHost, storageHost := newStorageRegistry(t, closeConnection(t))

	_, err := push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: darHost, tokens: staticTokens(darToken)}, nil, progressInterval)
	require.ErrorContains(t, err, `"http://`+storageHost+`/upload?X-Amz-Expires=REDACTED&X-Amz-Signature=REDACTED"`)
	assert.NotContains(t, err.Error(), signature)
	_, ok := errors.AsType[*url.Error](err)
	assert.True(t, ok)
}

func TestPushRedactsSignedQueryWhenSourceRedirectFails(t *testing.T) {
	isolateHome(t)
	storage := httptest.NewServer(closeConnection(t))
	t.Cleanup(storage.Close)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/" {
			http.Redirect(w, r, storage.URL+"/manifest?X-Amz-Signature="+signature, http.StatusTemporaryRedirect)
		}
	}))
	t.Cleanup(source.Close)
	srcRef := parseReference(t, source.Listener.Addr().String()+"/nvidia/cuda:13.4.1")

	_, err := push(cmdio.MockDiscard(t.Context()), srcRef, testNames, destination{host: "dar.invalid", tokens: staticTokens(darToken)}, nil, progressInterval)
	require.ErrorContains(t, err, `read source image `)
	assert.ErrorContains(t, err, `"`+storage.URL+`/manifest?X-Amz-Signature=REDACTED"`)
	assert.NotContains(t, err.Error(), signature)
	_, ok := errors.AsType[*url.Error](err)
	assert.True(t, ok)
}

func TestRedactQuery(t *testing.T) {
	inner := errors.New("connection reset")
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "query values",
			err:  &url.Error{Op: "Patch", URL: "https://storage.test/blob?X-Amz-Signature=" + signature + "&X-Amz-Expires=300", Err: inner},
			want: `Patch "https://storage.test/blob?X-Amz-Expires=REDACTED&X-Amz-Signature=REDACTED": connection reset`,
		},
		{
			name: "URL that does not parse",
			err:  &url.Error{Op: "parse", URL: "https://storage.test/%zz?X-Amz-Signature=" + signature, Err: inner},
			want: `parse "https://storage.test/%zz": connection reset`,
		},
		{
			name: "no URL error",
			err:  inner,
			want: "connection reset",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := redactQuery(tt.err)
			assert.EqualError(t, got, tt.want)
			assert.ErrorIs(t, got, inner)
		})
	}
}

func newSourceImage(t *testing.T) name.Reference {
	src := newTestRegistry(t, nil)
	img, err := random.Image(1024, 1)
	require.NoError(t, err)
	srcRef := parseReference(t, src.host+"/nvidia/cuda:13.4.1")
	require.NoError(t, remote.Push(srcRef, img))
	return srcRef
}

// newRejectingRegistry starts a registry that answers each blob upload start with status.
func newRejectingRegistry(t *testing.T, status int) string {
	dar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/":
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(dar.Close)
	return dar.Listener.Addr().String()
}

// newStorageRegistry starts a registry that moves each blob upload to a signed URL on a storage host, which
// storage serves. It returns the registry host and the storage host.
func newStorageRegistry(t *testing.T, storage http.HandlerFunc) (string, string) {
	storageServer := httptest.NewServer(storage)
	t.Cleanup(storageServer.Close)
	dar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/":
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusNotFound)
		default:
			w.Header().Set("Location", storageServer.URL+"/upload?X-Amz-Signature="+signature+"&X-Amz-Expires=300")
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(dar.Close)
	return dar.Listener.Addr().String(), storageServer.Listener.Addr().String()
}

// closeConnection closes the connection without a response, so that http.Client returns a *url.Error.
func closeConnection(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if assert.NoError(t, err) {
			assert.NoError(t, conn.Close())
		}
	}
}

func TestProfileOrHost(t *testing.T) {
	assert.Equal(t, `profile "dev"`, profileOrHost(&config.Config{Profile: "dev", Host: "https://workspace.test"}))
	assert.Equal(t, "host https://workspace.test", profileOrHost(&config.Config{Host: "https://workspace.test"}))
}

func TestDARLimitationsURL(t *testing.T) {
	tests := []struct {
		cloud environment.Cloud
		want  string
	}{
		{
			cloud: environment.CloudAWS,
			want:  "https://docs.databricks.com/aws/en/artifact-registry/index.md#limitations",
		},
		{
			cloud: environment.CloudAzure,
			want:  "https://learn.microsoft.com/azure/databricks/artifact-registry/?accept=text/markdown#limitations",
		},
		{
			cloud: environment.CloudGCP,
			want:  "https://docs.databricks.com/gcp/en/artifact-registry/index.md#limitations",
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.cloud), func(t *testing.T) {
			assert.Equal(t, tt.want, darLimitationsURL(&config.Config{Cloud: tt.cloud}))
		})
	}
}

func TestDARTransportRefusesDARCredentialsForOtherHosts(t *testing.T) {
	const host = "123.container.us-west-2.cloud.databricks.com"
	for _, tt := range []struct {
		name     string
		url      string
		username string
		wantErr  string
	}{
		{
			name:     "DAR credentials to another host",
			url:      "https://realm.example.test/token",
			username: "oauthtoken",
			wantErr:  "refusing to send Databricks Artifact Registry credentials to realm.example.test",
		},
		{
			name:     "DAR credentials to the DAR host",
			url:      "https://" + host + "/v2/",
			username: "oauthtoken",
		},
		{
			name:     "other credentials to another host",
			url:      "https://registry.example.test/v2/",
			username: "reader",
		},
		{
			name: "no credentials to another host",
			url:  "https://registry.example.test/v2/",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var forwarded bool
			transport := darTransport{host: host, inner: roundTripFunc(func(*http.Request) (*http.Response, error) {
				forwarded = true
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			})}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tt.url, nil)
			require.NoError(t, err)
			if tt.username != "" {
				req.SetBasicAuth(tt.username, darToken)
			}

			resp, err := transport.RoundTrip(req)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				assert.False(t, forwarded)
				return
			}
			require.NoError(t, err)
			assert.NoError(t, resp.Body.Close())
			assert.True(t, forwarded)
		})
	}
}

func TestPushRefusesDARCredentialsForBearerRealmOnAnotherHost(t *testing.T) {
	isolateHome(t)
	var realmRequests atomic.Int32
	realm := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		realmRequests.Add(1)
	}))
	t.Cleanup(realm.Close)
	_, realmPort, err := net.SplitHostPort(realm.Listener.Addr().String())
	require.NoError(t, err)
	// go-containerregistry refuses a realm on the loopback IP with another port, but not on the name localhost.
	realmHost := "localhost:" + realmPort
	dar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="http://`+realmHost+`/token",service="dar"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(dar.Close)
	darHost := dar.Listener.Addr().String()
	src := newTestRegistry(t, nil)
	img, err := random.Image(1024, 1)
	require.NoError(t, err)
	require.NoError(t, remote.Push(parseReference(t, src.host+"/nvidia/cuda:13.4.1"), img))

	for _, tt := range []struct {
		name   string
		source string
	}{
		{
			name:   "source on another registry",
			source: src.host + "/nvidia/cuda:13.4.1",
		},
		{
			name:   "source on the DAR host",
			source: darHost + "/main.training.cuda:13.4.1",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := push(cmdio.MockDiscard(t.Context()), parseReference(t, tt.source), testNames, destination{host: darHost, tokens: staticTokens(darToken)}, nil, progressInterval)
			require.ErrorContains(t, err, "refusing to send Databricks Artifact Registry credentials to "+realmHost)
			assert.NotContains(t, err.Error(), darToken)
		})
	}
	assert.Zero(t, realmRequests.Load())
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func isolateHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dockerConfig := filepath.Join(home, ".docker")
	t.Setenv("DOCKER_CONFIG", dockerConfig)
	require.NoError(t, os.Mkdir(dockerConfig, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dockerConfig, "config.json"), []byte("{}"), 0o600))
	return home
}

// testRegistry is an in-memory registry that redirects blob reads to a second host, as registries that keep blobs in storage do.
type testRegistry struct {
	host     string
	blobHost string

	mu       sync.Mutex
	requests []testRequest
}

type testRequest struct {
	host          string
	route         string
	authorization string
}

func newTestRegistry(t *testing.T, authorize func(*http.Request) bool) *testRegistry {
	r := &testRegistry{}
	inner := registry.New()
	blobs := httptest.NewServer(r.record(inner))
	t.Cleanup(blobs.Close)
	server := httptest.NewServer(r.record(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if authorize != nil && !authorize(req) {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if (req.Method == http.MethodGet || req.Method == http.MethodHead) && strings.Contains(req.URL.Path, "/blobs/sha256:") {
			http.Redirect(w, req, blobs.URL+req.URL.Path, http.StatusTemporaryRedirect)
			return
		}
		inner.ServeHTTP(w, req)
	})))
	t.Cleanup(server.Close)
	r.host = server.Listener.Addr().String()
	r.blobHost = blobs.Listener.Addr().String()
	return r
}

func (r *testRegistry) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.requests = append(r.requests, testRequest{
			host:          req.Host,
			route:         req.Method + " " + req.URL.Path,
			authorization: req.Header.Get("Authorization"),
		})
		r.mu.Unlock()
		next.ServeHTTP(w, req)
	})
}

func (r *testRegistry) authorizations(host, routePrefix string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var got []string
	for _, req := range r.requests {
		if req.host == host && strings.HasPrefix(req.route, routePrefix) {
			got = append(got, req.authorization)
		}
	}
	return got
}

func (r *testRegistry) requestCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.requests)
}

func acceptBasic(username string, passwords ...string) func(*http.Request) bool {
	return func(req *http.Request) bool {
		user, password, ok := req.BasicAuth()
		return ok && user == username && slices.Contains(passwords, password)
	}
}

func basicAuthorization(username, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+password))
}

func darAuth() remote.Option {
	return remote.WithAuth(&authn.Basic{Username: "oauthtoken", Password: darToken})
}

func staticTokens(token string) sdkauth.TokenSource {
	return sdkauth.TokenSourceFn(func(context.Context) (*oauth2.Token, error) {
		return &oauth2.Token{AccessToken: token}, nil
	})
}

func parseReference(t *testing.T, s string) name.Reference {
	ref, err := name.ParseReference(s)
	require.NoError(t, err)
	return ref
}
