package ernieclient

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

// TestRedirect checks that the access_token query parameter, which
// net/http copies into the Referer header on a redirect, follows a
// redirect on the ERNIE host but not one to another host.
func TestRedirect(t *testing.T) {
	tests := []struct {
		name     string
		location string
		want     bool
	}{
		{"same host", "https://aip.baidubce.com/end", true},
		{"cross host", "https://other.example/end", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got http.Header
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/end" {
					http.Redirect(w, r, tt.location, http.StatusTemporaryRedirect)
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

			client, err := New(WithAccessToken("secret"))
			if err != nil {
				t.Fatal(err)
			}
			_, _ = client.CreateEmbedding(context.Background(), []string{"hello"})
			if got == nil {
				t.Fatal("redirect not followed")
			}
			ref := got.Get("Referer")
			if kept := strings.Contains(ref, "secret"); kept != tt.want {
				t.Errorf("access_token in Referer = %v, want %v (Referer %q)", kept, tt.want, ref)
			}
		})
	}
}
