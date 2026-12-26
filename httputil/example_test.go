package httputil_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/tmc/langchaingo/httputil"
)

func ExampleCheckRedirect() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, _ := strings.Cut(r.Host, ":")
		if host != "localhost" {
			// Redirect to the same server under another host name.
			http.Redirect(w, r, "http://localhost:"+port+"/", http.StatusFound)
			return
		}
		fmt.Printf("Api-Key: %q\n", r.Header.Get("Api-Key"))
	}))
	defer srv.Close()

	client := &http.Client{CheckRedirect: httputil.CheckRedirect}
	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		panic(err)
	}
	req.Header.Set("Api-Key", "secret")
	resp, err := client.Do(req)
	if err != nil {
		panic(err)
	}
	resp.Body.Close()
	// Output: Api-Key: ""
}
