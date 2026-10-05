package qdrant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/httputil"
)

// TestDoRequestRedirect checks that the api-key header follows a redirect
// on the same host but not one from 127.0.0.1 to localhost, also when
// httputil.DefaultClient has been replaced by a client without a redirect
// policy.
func TestDoRequestRedirect(t *testing.T) {
	tests := []struct {
		name     string
		client   *http.Client
		sameHost bool
	}{
		{"default client same host", httputil.DefaultClient, true},
		{"default client cross host", httputil.DefaultClient, false},
		{"plain client same host", &http.Client{}, true},
		{"plain client cross host", &http.Client{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := httputil.DefaultClient
			httputil.DefaultClient = tt.client
			defer func() { httputil.DefaultClient = old }()

			var got http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/start" {
					host := r.Host
					if !tt.sameHost {
						host = "localhost:" + strings.Split(r.Host, ":")[1]
					}
					http.Redirect(w, r, "http://"+host+"/end", http.StatusFound)
					return
				}
				got = r.Header.Clone()
			}))
			defer srv.Close()

			u, err := url.Parse(srv.URL + "/start")
			if err != nil {
				t.Fatal(err)
			}
			body, _, err := DoRequest(context.Background(), *u, "secret", http.MethodGet, nil)
			if err != nil {
				t.Fatal(err)
			}
			body.Close()
			if got == nil {
				t.Fatal("redirect not followed")
			}
			if kept := got.Get("Api-Key") != ""; kept != tt.sameHost {
				t.Errorf("api-key kept = %v, want %v", kept, tt.sameHost)
			}
		})
	}
}
