package httputil

import (
	"errors"
	"net/http"
	"slices"

	"github.com/tmc/langchaingo/internal/redirecthost"
)

// credentialHeaders lists the request headers that carry API credentials
// but that net/http does not treat as sensitive. On a redirect to another
// host, net/http drops Authorization, Cookie and similar headers; it copies
// these unchanged.
var credentialHeaders = []string{
	"Api-Key",        // Azure OpenAI, Azure AI Search, Qdrant
	"X-Api-Key",      // Anthropic, Zapier NLA
	"X-Goog-Api-Key", // Google AI
}

// CheckRedirect is a redirect policy for [http.Client].
// Like the net/http default, it stops after 10 redirects.
// In addition, it removes the API credential headers Api-Key, X-Api-Key and
// X-Goog-Api-Key when a redirect leaves the host of the initial request.
// It follows the rule net/http applies to the Authorization header:
// the headers are kept while every redirect goes to the initial host
// or to a subdomain of it, and once dropped they stay dropped.
//
// [DefaultClient], [LoggingClient] and [JSONDebugClient] use CheckRedirect.
// A custom [http.Client] that sends any of these headers should use it too.
func CheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if leftHost(req, via) {
		for k := range req.Header {
			if slices.Contains(credentialHeaders, http.CanonicalHeaderKey(k)) {
				delete(req.Header, k)
			}
		}
	}
	return nil
}

// leftHost reports whether any request in the redirect chain ending in req
// went to a host other than the initial host or its subdomains.
// net/http copies headers from the initial request on every hop,
// so the whole chain must be checked, not only the last hop.
func leftHost(req *http.Request, via []*http.Request) bool {
	initial := via[0].URL
	for _, r := range via[1:] {
		if !redirecthost.Within(initial, r.URL) {
			return true
		}
	}
	return !redirecthost.Within(initial, req.URL)
}
