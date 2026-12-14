package httputil

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckRedirect(t *testing.T) {
	tests := []struct {
		name string
		urls []string // initial request, then each redirect
		want bool     // credential headers kept on the last request
	}{
		{"same host", []string{"https://api.example.com/a", "https://api.example.com/b"}, true},
		{"other port", []string{"https://api.example.com/a", "https://api.example.com:8443/b"}, true},
		{"subdomain", []string{"https://example.com/a", "https://eu.example.com/b"}, true},
		{"nested subdomain", []string{"https://example.com/a", "https://a.b.example.com/b"}, true},
		{"parent domain", []string{"https://eu.example.com/a", "https://example.com/b"}, false},
		{"other host", []string{"https://api.example.com/a", "https://evil.test/b"}, false},
		{"suffix not subdomain", []string{"https://example.com/a", "https://evilexample.com/b"}, false},
		{"case differs", []string{"https://example.com/a", "https://EXAMPLE.com/b"}, false},
		{"ip", []string{"http://127.0.0.1:1/a", "http://127.0.0.1:2/b"}, true},
		{"ip to name", []string{"http://127.0.0.1/a", "http://localhost/b"}, false},
		{"ipv6", []string{"http://[::1]/a", "http://[::1]:8080/b"}, true},
		{"ipv6 zone", []string{"http://example.com/a", "http://[fe80::1%25.example.com]/b"}, false},
		{"away and back", []string{"https://example.com/a", "https://evil.test/b", "https://example.com/c"}, false},
		{"downgrade", []string{"https://example.com/a", "http://example.com/b"}, false},
		{"downgrade same port", []string{"https://example.com/a", "http://example.com:443/b"}, false},
		{"downgrade subdomain", []string{"https://example.com/a", "http://eu.example.com/b"}, false},
		{"downgrade and back", []string{"https://example.com/a", "http://example.com/b", "https://example.com/c"}, false},
		{"upgrade", []string{"http://example.com/a", "https://example.com/b"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var via []*http.Request
			for _, u := range tt.urls[:len(tt.urls)-1] {
				via = append(via, httptest.NewRequest(http.MethodGet, u, nil))
			}
			req := httptest.NewRequest(http.MethodGet, tt.urls[len(tt.urls)-1], nil)
			req.Header.Set("Api-Key", "k1")
			req.Header.Set("X-Api-Key", "k2")
			req.Header.Set("X-Goog-Api-Key", "k3")
			req.Header["x-api-key"] = []string{"k4"} // not canonical
			req.Header.Set("Authorization", "Bearer k5")
			req.Header.Set("Cookie", "k=k6")
			req.Header.Set("Referer", "https://example.com/a?api_key=k7")
			req.Header.Set("Accept", "application/json")

			if err := CheckRedirect(req, via); err != nil {
				t.Fatalf("CheckRedirect: %v", err)
			}
			for _, k := range []string{"Api-Key", "X-Api-Key", "X-Goog-Api-Key", "x-api-key", "Authorization", "Cookie", "Referer"} {
				if _, ok := req.Header[k]; ok != tt.want {
					t.Errorf("header %s present = %v, want %v", k, ok, tt.want)
				}
			}
			if req.Header.Get("Accept") == "" {
				t.Errorf("Accept header dropped")
			}
		})
	}
}

func TestCheckRedirectLimit(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = req
	}
	if err := CheckRedirect(req, via[:9]); err != nil {
		t.Errorf("CheckRedirect after 9 redirects: %v", err)
	}
	if err := CheckRedirect(req, via); err == nil {
		t.Errorf("CheckRedirect after 10 redirects: no error")
	}
}

// TestDefaultClientRedirect checks the headers that arrive at the server
// after a redirect that stays on the same host and one that moves from
// 127.0.0.1 to localhost.
func TestDefaultClientRedirect(t *testing.T) {
	for _, c := range []struct {
		name   string
		client *http.Client
	}{
		{"DefaultClient", DefaultClient},
		{"LoggingClient", LoggingClient},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, tt := range []struct {
				name     string
				sameHost bool
			}{
				{"same host", true},
				{"cross host", false},
			} {
				t.Run(tt.name, func(t *testing.T) {
					var got http.Header
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path == "/start" {
							u := *r.URL
							u.Scheme, u.Host, u.Path = "http", r.Host, "/end"
							if !tt.sameHost {
								u.Host = "localhost:" + strings.Split(r.Host, ":")[1]
							}
							http.Redirect(w, r, u.String(), http.StatusFound)
							return
						}
						got = r.Header.Clone()
					}))
					defer srv.Close()

					req, err := http.NewRequest(http.MethodGet, srv.URL+"/start", nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Api-Key", "secret")
					req.Header.Set("Authorization", "Bearer secret")
					resp, err := c.client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					resp.Body.Close()
					if got == nil {
						t.Fatal("redirect not followed")
					}
					for _, k := range []string{"Api-Key", "Authorization"} {
						if kept := got.Get(k) != ""; kept != tt.sameHost {
							t.Errorf("%s kept = %v, want %v", k, kept, tt.sameHost)
						}
					}
				})
			}
		})
	}
}

// TestCheckRedirectClient follows real redirects through an [http.Client]
// using CheckRedirect. Requests for port 443 of any host go to an HTTPS
// test server and requests for port 80 to an HTTP one, so that the chain
// can change host and scheme. Each request starts at
// https://example.com/start?api_key=secret.
func TestCheckRedirectClient(t *testing.T) {
	tests := []struct {
		name     string
		location string // redirect target of /start
		want     bool   // credentials and Referer arrive at /end
	}{
		{"same host", "https://example.com/end", true},
		{"subdomain", "https://api.example.com/end", true},
		{"cross host", "https://127.0.0.1/end", false},
		{"downgrade", "http://example.com/end", false},
		{"cross host downgrade", "http://127.0.0.1/end", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got http.Header
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/start" {
					http.Redirect(w, r, tt.location, http.StatusFound)
					return
				}
				got = r.Header.Clone()
			})
			tlsSrv := httptest.NewTLSServer(h)
			defer tlsSrv.Close()
			plainSrv := httptest.NewServer(h)
			defer plainSrv.Close()

			tr := tlsSrv.Client().Transport.(*http.Transport).Clone()
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				dst := plainSrv.Listener.Addr().String()
				if strings.HasSuffix(addr, ":443") {
					dst = tlsSrv.Listener.Addr().String()
				}
				return (&net.Dialer{}).DialContext(ctx, network, dst)
			}
			client := &http.Client{Transport: tr, CheckRedirect: CheckRedirect}

			req, err := http.NewRequest(http.MethodGet, "https://example.com/start?api_key=secret", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Api-Key", "secret")
			req.Header.Set("Authorization", "Bearer secret")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got == nil {
				t.Fatal("redirect not followed")
			}
			for _, k := range []string{"Api-Key", "Authorization", "Referer"} {
				if kept := got.Get(k) != ""; kept != tt.want {
					t.Errorf("%s kept = %v, want %v (%q)", k, kept, tt.want, got.Get(k))
				}
			}
		})
	}
}

func TestCheckRedirectEmptyVia(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://example.com/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", "secret")
	if err := CheckRedirect(req, nil); err != nil {
		t.Fatalf("CheckRedirect(req, nil) = %v, want nil", err)
	}
	if got := req.Header.Get("Ocp-Apim-Subscription-Key"); got != "secret" {
		t.Fatalf("header = %q, want %q", got, "secret")
	}
}
