package filesapi_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newStorageClient starts a fake server with the file downloadDir/f.
func newStorageClient(t *testing.T) multipartClient {
	c := newDownloadClient(t)
	c.put(downloadDir+"/f", []byte("hello"))
	return c
}

// mintDownloadURL asks for a download URL of downloadDir/f that expires at
// expireTime, and returns the answer's status and URL.
func (c multipartClient) mintDownloadURL(expireTime string) (int, string) {
	status, _, out := c.do("POST", c.url+"/api/2.0/fs/create-download-url?path="+url.QueryEscape(downloadDir+"/f")+"&expire_time="+expireTime, nil)
	var resp struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(out, &resp)
	return status, resp.URL
}

// Presigned URLs point at the storage host, not the workspace's.
func TestStorageServesPresignedURLs(t *testing.T) {
	c := newStorageClient(t)
	u, err := url.Parse(c.downloadURL(downloadDir + "/f"))
	require.NoError(t, err)
	workspace, err := url.Parse(c.url)
	require.NoError(t, err)
	assert.NotEqual(t, workspace.Host, u.Host)

	status, _, body := c.send("GET", u.String(), http.Header{}, nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "hello", string(body))

	// The storage host serves only presigned URLs.
	status, _, body = c.send("GET", u.Scheme+"://"+u.Host+"/api/2.0/fs/files"+downloadDir+"/f", http.Header{}, nil)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Contains(t, string(body), "<Code>NoSuchKey</Code>")
}

// A presigned URL takes no credentials: one sent with the workspace's is
// rejected, as S3 rejects it, so a client that leaks them fails.
func TestStorageRejectsCredentials(t *testing.T) {
	c := newStorageClient(t)
	status, _, body := c.do("GET", c.downloadURL(downloadDir+"/f"), nil)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "<Code>InvalidArgument</Code>")

	_, partURL := c.partURL("/hello.txt")
	status, _, body = c.do("PUT", partURL, []byte("hello"))
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "<Code>InvalidArgument</Code>")
}

// A URL the workspace didn't mint is refused.
func TestStorageRejectsUnmintedURL(t *testing.T) {
	c := newStorageClient(t)
	forged := strings.Replace(c.downloadURL(downloadDir+"/f"), "/f", "/g", 1)
	status, _, body := c.send("GET", forged, http.Header{}, nil)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Contains(t, string(body), "<Code>SignatureDoesNotMatch</Code>")
}

// A URL past its expire_time is refused with the answer the SDKs read as an
// expired URL.
func TestStorageRejectsExpiredURL(t *testing.T) {
	c := newStorageClient(t)
	status, expired := c.mintDownloadURL("2020-01-01T00:00:00Z")
	require.Equal(t, http.StatusOK, status)

	status, header, body := c.send("GET", expired, http.Header{}, nil)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, "application/xml", header.Get("Content-Type"))
	assert.Contains(t, string(body), "<Code>AccessDenied</Code><Message>Request has expired</Message>")

	status, _ = c.mintDownloadURL("bad")
	assert.Equal(t, http.StatusBadRequest, status)
}

// After POST /__testserver/files/expire-urls, the next URLs minted have
// expired, and the one minted after them works: a client sees an expired URL
// and mints it again.
func TestStorageExpireNextURLs(t *testing.T) {
	c := newStorageClient(t)
	status, _, out := c.do("POST", c.url+"/__testserver/files/expire-urls", []byte(`{"count": 2}`))
	require.Equal(t, http.StatusOK, status, string(out))

	for range 2 {
		status, _, body := c.send("GET", c.downloadURL(downloadDir+"/f"), http.Header{}, nil)
		assert.Equal(t, http.StatusForbidden, status)
		assert.Contains(t, string(body), "Request has expired")
	}
	status, _, body := c.send("GET", c.downloadURL(downloadDir+"/f"), http.Header{}, nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "hello", string(body))

	_, partURL := c.partURL("/hello.txt")
	status, _, _ = c.send("PUT", partURL, http.Header{}, []byte("hello"))
	assert.Equal(t, http.StatusOK, status, "part URLs work once the count is spent")
}
