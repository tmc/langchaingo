package azureaisearch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRedirect checks that the api-key header follows a redirect on the
// same host but not one from 127.0.0.1 to localhost.
func TestRedirect(t *testing.T) {
	t.Setenv(EnvironmentVariableAPIKey, "")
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
				if r.URL.Path != "/end" {
					host := r.Host
					if !tt.sameHost {
						host = "localhost:" + strings.Split(r.Host, ":")[1]
					}
					http.Redirect(w, r, "http://"+host+"/end", http.StatusTemporaryRedirect)
					return
				}
				got = r.Header.Clone()
				_, _ = w.Write([]byte("{}"))
			}))
			defer srv.Close()

			s, err := New(WithEndpoint(srv.URL), WithAPIKey("secret"), WithEmbedder(&testEmbedder{}))
			if err != nil {
				t.Fatal(err)
			}
			var out map[string]any
			_ = s.ListIndexes(context.Background(), &out)
			if got == nil {
				t.Fatal("redirect not followed")
			}
			if kept := got.Get("Api-Key") != ""; kept != tt.sameHost {
				t.Errorf("api-key kept = %v, want %v", kept, tt.sameHost)
			}
		})
	}
}
