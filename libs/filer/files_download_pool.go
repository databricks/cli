package filer

import (
	"io"
	"net/http"
	"sync"
)

// downloadConnections caps the connections the downloads of one FilesClient,
// that is one command, use at once for presigned GETs.
const downloadConnections = 16

// connectionPool sends each request on a connection of its own, up to n at
// once: a request waits for a free one. Each of its n transports serves one
// request at a time, and keeps its connection for the next.
//
// It works around two files/v2 defaults for presigned downloads (files
// v0.9.0). The engine forces them to HTTP/1.1, which a Databricks storage
// host refuses: the GET fails after about 1.3 s, and the download moves on to
// the next endpoint. And it sends all the ranges of a file on one connection,
// which HTTP/2 multiplexes, and a host ends the streams of a busy multiplexed
// connection early, so that each range resumed every few MB. On kartik-test
// (2026-12-03) the pool took a 1 GiB download from about 115 s to about 9 s.
type connectionPool struct {
	free chan *http.Transport
}

func newDownloadPool(n int) *http.Client {
	p := &connectionPool{free: make(chan *http.Transport, n)}
	for range n {
		// Presigned URLs authenticate themselves: no credentials, and no
		// whole-request timeout, which would cut a long transfer short.
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ResponseHeaderTimeout = cloudResponseHeaderTimeout
		p.free <- t
	}
	return &http.Client{Transport: p}
}

func (p *connectionPool) RoundTrip(r *http.Request) (*http.Response, error) {
	var t *http.Transport
	select {
	case t = <-p.free:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	resp, err := t.RoundTrip(r)
	if err != nil {
		p.free <- t
		return nil, err
	}
	resp.Body = &pooledBody{ReadCloser: resp.Body, release: sync.OnceFunc(func() { p.free <- t })}
	return resp, nil
}

// pooledBody returns its transport to the pool once it is read to the end or
// closed, whichever comes first.
type pooledBody struct {
	io.ReadCloser
	release func()
}

func (b *pooledBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.release()
	}
	return n, err
}

func (b *pooledBody) Close() error {
	err := b.ReadCloser.Close()
	b.release()
	return err
}
