package filesapi

// The cloud storage behind presigned URLs: a host of its own, which serves only
// the part PUTs and download GETs of the URLs the workspace minted. Like cloud
// storage, it authenticates a request by its URL alone and answers with XML
// errors (S3's, as the AWS workspaces the fake follows do).

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// StorageHost names the storage host in fault rules.
const StorageHost = "storage"

// registerStorage adds the storage host and its routes, and returns its URL.
func registerStorage(server Router) string {
	storageURL, storage := server.Host(StorageHost, func(Request) Response {
		return storageError(http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
	})

	storage.HandleFiles("PUT", presignedUploadPath+"/{key}/{token}/{part}", presigned(func(req Request) Response {
		return presignedUploadPart(req.Workspace, req.Vars["token"], req.Vars["part"], req.Body)
	}))

	storage.HandleFiles("GET", presignedDownloadPath+"/{key}/{path...}", presigned(func(req Request) Response {
		return filesDownload(req.Workspace, req.Vars["path"], req.Headers, true)
	}))

	return storageURL
}

// presigned serves a request to a presigned URL with handler once the URL
// checks out: minted by the workspace and not expired. The request must carry
// no credentials of its own, as a presigned URL takes none: a client that
// sends a workspace's credentials to cloud storage leaks them.
func presigned(handler HandlerFunc) HandlerFunc {
	return func(req Request) Response {
		if req.Headers.Get("Authorization") != "" {
			// AWS S3's answer to a presigned URL sent with an Authorization
			// header too. The SDKs don't read it as an expired URL.
			return storageError(http.StatusBadRequest, "InvalidArgument", "Only one auth mechanism allowed; only the X-Amz-Algorithm query parameter, Signature query string parameter or the Authorization header should be specified")
		}
		if req.Workspace == nil {
			// AWS S3's answer to a URL with a bad signature.
			return storageError(http.StatusForbidden, "SignatureDoesNotMatch", "The request signature we calculated does not match the signature you provided.")
		}
		unlock := req.Workspace.LockUnlock()
		resp, ok := checkURL(req.Workspace.FilesAPIState(), req.URL.Path, time.Now())
		unlock()
		if !ok {
			return resp
		}
		return handler(req)
	}
}

// storageError is an AWS S3 error answer: XML with the error's Code and
// Message.
func storageError(status int, code, message string) Response {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n<Error><Code>")
	b.WriteString(code)
	b.WriteString("</Code><Message>")
	b.WriteString(message)
	b.WriteString("</Message></Error>")
	return Response{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": {"application/xml"}},
		Body:       b.String(),
	}
}

// defaultURLLifetime is how long a URL minted without an expire_time lasts.
const defaultURLLifetime = time.Hour

// parseExpireTime parses the expire_time a client asks a URL to last until, in
// RFC 3339, as the SDKs send it.
func parseExpireTime(value string, now time.Time) (time.Time, bool) {
	if value == "" {
		return now.Add(defaultURLLifetime), true
	}
	t, err := time.Parse(time.RFC3339, value)
	return t, err == nil
}

// mintURL records the presigned URL with path, which expires at expires, and
// returns it on storageURL. A URL that expireNextURLs asked for expires at
// once. The caller must hold the workspace's lock.
//
// The fake keeps a URL's expiry rather than put it, and a signature, in the URL:
// those would change on every run, and tests record the URLs' paths and queries.
// Minting a URL again for the same path replaces it, unlike in cloud storage,
// where each URL stays valid on its own: a URL that expireNextURLs expires also
// ends an earlier one for the same path that another client still holds.
func mintURL(st *State, storageURL, path, escapedPath string, expires time.Time) string {
	if st.urls == nil {
		st.urls = map[string]time.Time{}
	}
	if st.expireNext > 0 {
		st.expireNext--
		expires = time.Time{}
	}
	st.urls[path] = expires
	return storageURL + escapedPath
}

// checkURL returns the answer to a presigned request for path, and false, if
// the workspace minted no URL for it or the URL has expired. The caller must
// hold the workspace's lock.
func checkURL(st *State, path string, now time.Time) (Response, bool) {
	expires, ok := st.urls[path]
	if !ok {
		// AWS S3's answer to a URL with a bad signature, which the SDKs don't
		// read as an expired URL: a URL no one minted can't be minted again.
		return storageError(http.StatusForbidden, "SignatureDoesNotMatch", "The request signature we calculated does not match the signature you provided."), false
	}
	if now.After(expires) {
		// AWS S3's answer to an expired presigned URL. It is, on purpose, the
		// answer the SDKs read as an expired URL and mint again: a 403 whose
		// XML has Code AccessDenied and Message exactly "Request has expired"
		// (cloudstorage.IsURLExpired in sdk-go files v0.11.0, which also
		// reads Azure's AuthenticationFailed).
		return storageError(http.StatusForbidden, "AccessDenied", "Request has expired"), false
	}
	return Response{}, true
}

// expireNextURLs implements POST /__testserver/files/expire-urls: the next
// count presigned URLs the workspace mints expire at once, so that a test can
// see a client mint them again.
func expireNextURLs(s Store, body []byte) Response {
	var req struct {
		Count int `json:"count"`
	}
	if s == nil {
		return filesAPIError(http.StatusUnauthorized, "UNAUTHENTICATED", "expire-urls needs a workspace token")
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Count < 0 {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "count must be a number of URLs")
	}
	defer s.LockUnlock()()
	s.FilesAPIState().expireNext = req.Count
	return Response{}
}
