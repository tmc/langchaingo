package wikipedia

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/internal/httprr"
)

const _userAgent = "langchaingo test (https://github.com/tmc/langchaingo)"

func TestWikipedia(t *testing.T) {
	ctx := context.Background()
	t.Parallel()

	// Setup httprr for HTTP requests
	rr := httprr.OpenForTest(t, http.DefaultTransport)
	t.Cleanup(func() { rr.Close() })

	tool := New(_userAgent, WithHTTPClient(rr.Client()))
	_, err := tool.Call(ctx, "america")
	require.NoError(t, err)
}

func TestWikipediaDocMaxCharsUsesCharacters(t *testing.T) {
	for _, extract := range []string{"你好世界", "éclair", "😀😁😂😃"} {
		t.Run(extract, func(t *testing.T) {
			transport := wikipediaCharacterTransport(func(req *http.Request) (*http.Response, error) {
				data := `{"query":{"search":[{"pageid":1}]}}`
				if req.URL.Query().Get("prop") == "extracts" {
					data = `{"query":{"pages":{"1":{"extract":"` + extract + `"}}}}`
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(data))}, nil
			})
			tool := New("test", WithHTTPClient(&http.Client{Transport: transport}))
			tool.DocMaxChars = 2
			got, err := tool.Call(context.Background(), "example")
			if err != nil {
				t.Fatal(err)
			}
			want := string([]rune(extract)[:2])
			if got != want || !utf8.ValidString(got) {
				t.Errorf("result = %q, want %q (valid UTF-8)", got, want)
			}
		})
	}
}

type wikipediaCharacterTransport func(*http.Request) (*http.Response, error)

func (f wikipediaCharacterTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
