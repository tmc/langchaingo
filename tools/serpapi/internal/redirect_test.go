package internal

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/httputil"
)

// TestSearchRedirect checks that the api_key query parameter, which
// net/http copies into the Referer header on a redirect, follows a
// redirect on the SerpAPI host but not one to another host.
func TestSearchRedirect(t *testing.T) {
	tests := []struct {
		name     string
		location string
		want     bool
	}{
		{"same host", "https://serpapi.com/end", true},
		{"cross host", "https://other.example/end", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got http.Header
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/search" {
					http.Redirect(w, r, tt.location, http.StatusFound)
					return
				}
				got = r.Header.Clone()
				w.Write([]byte("{}"))
			}))
			defer srv.Close()

			// Send every request to srv, keeping the redirect policy of
			// httputil.DefaultClient.
			tr := srv.Client().Transport.(*http.Transport).Clone()
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
			tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}
			old := httputil.DefaultClient
			c := *old
			c.Transport = tr
			httputil.DefaultClient = &c
			defer func() { httputil.DefaultClient = old }()

			_, _ = New("secret", nil).Search(context.Background(), "q")
			if got == nil {
				t.Fatal("redirect not followed")
			}
			ref := got.Get("Referer")
			if kept := strings.Contains(ref, "secret"); kept != tt.want {
				t.Errorf("api_key in Referer = %v, want %v (Referer %q)", kept, tt.want, ref)
			}
		})
	}
}
