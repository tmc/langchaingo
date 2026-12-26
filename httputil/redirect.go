package httputil

import (
	"errors"
	"net/http"
	"slices"

	"github.com/tmc/langchaingo/internal/redirecthost"
)

// credentialHeaders lists the request headers that CheckRedirect removes
// when a redirect may not carry credentials.
//
// Api-Key, X-Api-Key and X-Goog-Api-Key carry API credentials but are not
// treated as sensitive by net/http, which copies them to any host.
// Authorization, Cookie and the other headers net/http does treat as
// sensitive are dropped by net/http on a cross-host redirect but kept on a
// redirect from HTTPS to HTTP on the same host.
//
// Referer holds the URL of the previous request, which may contain a
// credential in its query, such as SerpAPI's api_key or ERNIE's
// access_token; net/http sets it on every redirect except one from HTTPS
// to HTTP.
var credentialHeaders = []string{
	"Api-Key",                   // Azure OpenAI, Azure AI Search, Qdrant
	"Ocp-Apim-Subscription-Key", // Azure API Management
	"X-Api-Key",                 // Anthropic, Zapier NLA
	"X-Goog-Api-Key",            // Google AI
	"Authorization",
	"Proxy-Authorization",
	"Www-Authenticate",
	"Cookie",
	"Cookie2",
	"Referer", // SerpAPI, ERNIE
}

// CheckRedirect is a redirect policy for [http.Client].
// Like the net/http default, it stops after 10 redirects.
// In addition, it removes credential headers when a redirect leaves the
// host of the initial request or goes from HTTPS to HTTP.
//
// It follows the rule net/http applies to the Authorization header:
// the headers are kept while every redirect goes to the initial host
// or to a subdomain of it, and once dropped they stay dropped.
// Unlike net/http, it also drops them on a redirect from HTTPS to HTTP,
// even on the same host.
//
// The headers removed are Api-Key, X-Api-Key and X-Goog-Api-Key, which
// net/http copies to any host; Authorization, Cookie and the other headers
// net/http treats as sensitive; and Referer, which net/http sets to the
// previous URL, including any credential in its query.
//
// [DefaultClient], [LoggingClient] and [JSONDebugClient] use CheckRedirect.
// A custom [http.Client] that sends credentials should use it too.
func CheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if dropCredentials(req, via) {
		for k := range req.Header {
			if slices.Contains(credentialHeaders, http.CanonicalHeaderKey(k)) {
				delete(req.Header, k)
			}
		}
	}
	return nil
}

// dropCredentials reports whether any request in the redirect chain ending in req
// went to a URL that credentials for the initial request may not be sent
// to, as decided by [redirecthost.Keep].
// net/http copies headers from the initial request on every hop,
// so the whole chain must be checked, not only the last hop.
func dropCredentials(req *http.Request, via []*http.Request) bool {
	if len(via) == 0 {
		return false
	}
	initial := via[0].URL
	for _, r := range via[1:] {
		if !redirecthost.Keep(initial, r.URL) {
			return true
		}
	}
	return !redirecthost.Keep(initial, req.URL)
}
