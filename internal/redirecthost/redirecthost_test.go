package redirecthost

import (
	"net/http"
	"net/url"
	"testing"
)

// chain returns the last request of a redirect chain through urls, linked
// as an [http.Client] links them.
func chain(urls ...string) *http.Request {
	var req *http.Request
	for _, s := range urls {
		u, err := url.Parse(s)
		if err != nil {
			panic(err)
		}
		next := &http.Request{URL: u}
		if req != nil {
			next.Response = &http.Response{Request: req}
		}
		req = next
	}
	return req
}

func TestLeft(t *testing.T) {
	broken := chain("https://a.example/")
	broken.Response = &http.Response{}
	for _, tt := range []struct {
		name string
		req  *http.Request
		want bool
	}{
		{"no redirect", chain("https://a.example/"), false},
		{"same host", chain("https://a.example/", "https://a.example/x"), false},
		{"other port", chain("https://a.example/", "https://a.example:8443/"), false},
		{"subdomain", chain("https://a.example/", "https://api.a.example/"), false},
		{"other host", chain("https://a.example/", "https://b.example/"), true},
		{"parent domain", chain("https://api.a.example/", "https://a.example/"), true},
		{"suffix only", chain("https://a.example/", "https://xa.example/"), true},
		{"left and back", chain("https://a.example/", "https://b.example/", "https://a.example/"), true},
		{"ipv6", chain("http://[::1]/", "http://[::1]:8080/"), false},
		{"broken chain", broken, true},
	} {
		if got := Left(tt.req); got != tt.want {
			t.Errorf("%s: Left = %v, want %v", tt.name, got, tt.want)
		}
	}
}
