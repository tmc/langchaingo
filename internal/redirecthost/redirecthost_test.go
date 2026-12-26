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
		{"downgrade", chain("https://a.example/", "http://a.example/"), true},
		{"downgrade subdomain", chain("https://a.example/", "http://api.a.example/"), true},
		{"downgrade and back", chain("https://a.example/", "http://a.example/", "https://a.example/"), true},
		{"upgrade", chain("http://a.example/", "https://a.example/"), false},
		{"broken chain", broken, true},
	} {
		if got := Left(tt.req); got != tt.want {
			t.Errorf("%s: Left = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestKeep(t *testing.T) {
	for _, tt := range []struct {
		initial, dest string
		want          bool
	}{
		{"https://a.example/", "https://a.example/x", true},
		{"https://a.example/", "https://api.a.example/", true},
		{"http://a.example/", "http://a.example/x", true},
		{"http://a.example/", "https://a.example/", true},
		{"https://a.example/", "http://a.example/", false},
		{"https://a.example/", "http://a.example:443/", false},
		{"https://a.example/", "https://b.example/", false},
	} {
		initial, err := url.Parse(tt.initial)
		if err != nil {
			t.Fatal(err)
		}
		dest, err := url.Parse(tt.dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := Keep(initial, dest); got != tt.want {
			t.Errorf("Keep(%s, %s) = %v, want %v", tt.initial, tt.dest, got, tt.want)
		}
	}
}
