package googleai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/option"
)

// TestRedirect checks that the key query parameter follows a redirect on
// the same host but not one from 127.0.0.1 to localhost, with and without
// a caller-supplied HTTP client.
func TestRedirect(t *testing.T) {
	for _, tt := range []struct {
		name     string
		sameHost bool
		client   *http.Client
	}{
		{"same host", true, &http.Client{}},
		{"cross host", false, &http.Client{}},
		{"default client same host", true, nil},
		{"default client cross host", false, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/end") {
					host := r.Host
					if !tt.sameHost {
						host = "localhost:" + strings.Split(r.Host, ":")[1]
					}
					http.Redirect(w, r, "http://"+host+"/end"+r.URL.Path, http.StatusTemporaryRedirect)
					return
				}
				got = r
			}))
			defer srv.Close()

			opts := []Option{
				WithAPIKey("secret"),
				func(o *Options) {
					o.ClientOptions = append(o.ClientOptions, option.WithEndpoint(srv.URL))
				},
			}
			if tt.client != nil {
				opts = append(opts, WithRest(), WithHTTPClient(tt.client))
			}
			llm, err := New(context.Background(), opts...)
			if err != nil {
				t.Fatal(err)
			}
			defer llm.Close()
			_, _ = llm.CreateEmbedding(context.Background(), []string{"hello"})
			if got == nil {
				t.Fatal("redirect not followed")
			}
			if kept := got.URL.Query().Get("key") != ""; kept != tt.sameHost {
				t.Errorf("key kept = %v, want %v", kept, tt.sameHost)
			}
		})
	}
}
