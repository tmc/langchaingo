package anthropic_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms/anthropic"
)

// TestRedirect checks that the x-api-key header follows a redirect on the
// same host but not one from 127.0.0.1 to localhost.
func TestRedirect(t *testing.T) {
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
			}))
			defer srv.Close()

			llm, err := anthropic.New(anthropic.WithToken("secret"), anthropic.WithBaseURL(srv.URL))
			if err != nil {
				t.Fatal(err)
			}
			_, _ = llm.Call(context.Background(), "hello") // the response is empty
			if got == nil {
				t.Fatal("redirect not followed")
			}
			if kept := got.Get("X-Api-Key") != ""; kept != tt.sameHost {
				t.Errorf("x-api-key kept = %v, want %v", kept, tt.sameHost)
			}
		})
	}
}
