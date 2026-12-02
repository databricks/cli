package testproxy

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
)

// filesEndpointsPath lists the hosts the files/v2 transfer engine sends a
// Volume's file transfers to.
const filesEndpointsPath = "/api/2.0/fs/endpoints"

// rewriteFilesEndpoints points the endpoints on the upstream host at the proxy
// and leaves out those on other hosts, such as Files API 3.0. The proxy only
// forwards to the upstream host, and the client's token is valid only through
// the proxy: without the rewrite, the client would send its transfers to the
// upstream hosts directly, where that token is rejected. Presigned URLs carry
// their own signature, so the client still sends them straight to cloud
// storage. A body that isn't an endpoints list is returned unchanged.
//
// The proxy is plain http, which the engine doesn't take for Files API 3.0,
// so a 3.0 endpoint on the upstream host is lost too. A list left empty makes
// the engine use its built-in endpoints, which are on the host it is
// configured with: the proxy.
func (s *ProxyServer) rewriteFilesEndpoints(body []byte) []byte {
	// UseNumber keeps numbers such as ttl_seconds as the upstream sent them.
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var resp map[string]any
	if err := dec.Decode(&resp); err != nil {
		return body
	}
	endpoints, ok := resp["endpoints"].([]any)
	if !ok {
		return body
	}
	kept := make([]any, 0, len(endpoints))
	for _, e := range endpoints {
		// Like the engine, skip an entry that isn't an endpoint.
		ep, ok := e.(map[string]any)
		if !ok {
			continue
		}
		hostname, _ := ep["hostname"].(string)
		scheme, _ := ep["scheme"].(string)
		if !sameHost(scheme, hostname, s.upstreamOrigin) {
			continue
		}
		ep["scheme"] = s.origin.Scheme
		ep["hostname"] = s.origin.Host
		kept = append(kept, ep)
	}
	resp["endpoints"] = kept
	out, err := json.Marshal(resp)
	if err != nil {
		return body
	}
	return out
}

// sameHost reports whether hostname, reached over scheme, is u's host: case
// insensitively, with the scheme's default port filled in, as the engine
// compares hosts.
func sameHost(scheme, hostname string, u *url.URL) bool {
	return strings.EqualFold(withPort(scheme, hostname), withPort(u.Scheme, u.Host))
}

func withPort(scheme, host string) string {
	if strings.Contains(host, ":") {
		return host
	}
	if scheme == "http" {
		return host + ":80"
	}
	return host + ":443"
}
