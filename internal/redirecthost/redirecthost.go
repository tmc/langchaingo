// Package redirecthost decides whether credentials sent with a request may
// also be sent on a redirect, using the rule net/http applies to the
// Authorization header.
package redirecthost

import (
	"net/http"
	"net/url"
	"strings"
)

// Within reports whether dest has the same host as initial or is a
// subdomain of it, ignoring ports, as net/http's shouldCopyHeaderOnRedirect
// does. Unlike net/http, it compares host names as written, without IDNA
// conversion; that can only report false where net/http reports true.
func Within(initial, dest *url.URL) bool {
	sub, parent := dest.Hostname(), initial.Hostname()
	if sub == parent {
		return true
	}
	// An IPv6 address, possibly with a zone, is never a subdomain.
	if strings.ContainsAny(sub, ":%") {
		return false
	}
	return strings.HasSuffix(sub, "."+parent)
}

// Left reports whether req is a redirect, made by an [http.Client], whose
// chain of requests has at any hop left the host of the initial request
// (and its subdomains). It is meant for use in an [http.RoundTripper],
// which sees one hop at a time: the chain is found by following
// req.Response.Request. If the chain is broken, Left reports true.
func Left(req *http.Request) bool {
	var urls []*url.URL
	for r := req; r.Response != nil; r = r.Response.Request {
		if r.Response.Request == nil {
			return true
		}
		urls = append(urls, r.URL)
		req = r.Response.Request
	}
	for _, u := range urls {
		if !Within(req.URL, u) {
			return true
		}
	}
	return false
}
