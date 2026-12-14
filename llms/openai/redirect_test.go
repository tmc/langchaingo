package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRedirect checks that the credential header follows a redirect on the
// same host but not one from 127.0.0.1 to localhost.
func TestRedirect(t *testing.T) {
	for _, tt := range []struct {
		name     string
		apiType  APIType
		header   string
		sameHost bool
	}{
		{"azure same host", APITypeAzure, "Api-Key", true},
		{"azure cross host", APITypeAzure, "Api-Key", false},
		{"openai same host", APITypeOpenAI, "Authorization", true},
		{"openai cross host", APITypeOpenAI, "Authorization", false},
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

			llm, err := New(
				WithToken("secret"),
				WithBaseURL(srv.URL),
				WithAPIType(tt.apiType),
				WithAPIVersion("2024-06-01"),
				WithModel("gpt-4o"),
			)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = llm.Call(context.Background(), "hello") // the response is empty
			if got == nil {
				t.Fatal("redirect not followed")
			}
			if kept := got.Get(tt.header) != ""; kept != tt.sameHost {
				t.Errorf("%s kept = %v, want %v", tt.header, kept, tt.sameHost)
			}
		})
	}
}
