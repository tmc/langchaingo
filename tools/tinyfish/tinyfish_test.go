package tinyfish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRequiresAPIKey(t *testing.T) {
	t.Setenv("TINYFISH_API_KEY", "")
	_, err := NewSearch()
	require.ErrorIs(t, err, ErrMissingAPIKey)
	_, err = NewFetch()
	require.ErrorIs(t, err, ErrMissingAPIKey)
}

func TestSearch(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "test-key", r.Header.Get("X-API-Key"))
		assert.Equal(t, "langchaingo", r.Header.Get("X-TF-Client-Name"))
		q := r.URL.Query()
		assert.Equal(t, "go generics", q.Get("query"))
		assert.Equal(t, "US", q.Get("location"))
		assert.Equal(t, "go.dev,github.com", q.Get("include_domains"))
		assert.Empty(t, q.Get("exclude_domains"))
		_, _ = w.Write([]byte(`{"query":"go generics","results":[
			{"position":1,"title":"Generics","url":"https://go.dev/doc/tutorial/generics","snippet":"Tutorial","date":"2026-01-02"},
			{"position":2,"title":"Two","url":"https://github.com/x","snippet":"Second"},
			{"position":3,"title":"Three","url":"https://github.com/y","snippet":"Third"}]}`))
	}))
	defer srv.Close()

	tool, err := NewSearch(WithAPIKey("test-key"), WithBaseURL(srv.URL), WithMaxResults(2),
		WithLocation("US"), WithIncludeDomains("go.dev", "github.com"))
	require.NoError(t, err)
	assert.Equal(t, "tinyfish_search", tool.Name())
	assert.NotEmpty(t, tool.Description())

	out, err := tool.Call(context.Background(), " go generics ")
	require.NoError(t, err)
	assert.Contains(t, out, "URL: https://go.dev/doc/tutorial/generics")
	assert.Contains(t, out, "Date: 2026-01-02")
	assert.Contains(t, out, "Title: Two")
	assert.NotContains(t, out, "Three")
}

func TestSearchEmptyQuery(t *testing.T) {
	t.Parallel()
	tool, err := NewSearch(WithAPIKey("k"), WithBaseURL("http://unused.invalid"))
	require.NoError(t, err)
	_, err = tool.Call(context.Background(), "  ")
	require.Error(t, err)
}

func TestSearchHTTPError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	tool, err := NewSearch(WithAPIKey("k"), WithBaseURL(srv.URL))
	require.NoError(t, err)
	_, err = tool.Call(context.Background(), "q")
	require.ErrorContains(t, err, "401")
}

func TestSearchNoResults(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	tool, err := NewSearch(WithAPIKey("k"), WithBaseURL(srv.URL))
	require.NoError(t, err)
	out, err := tool.Call(context.Background(), "q")
	require.NoError(t, err)
	assert.Equal(t, "No results found.", out)
}

func TestFetch(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "langchaingo", r.Header.Get("X-TF-Client-Name"))
		var body struct {
			URLs   []string `json:"urls"`
			Format string   `json:"format"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, []string{"https://a.example", "https://b.example"}, body.URLs)
		assert.Equal(t, "markdown", body.Format)
		_, _ = w.Write([]byte(`{"results":[{"url":"https://a.example","title":"A","text":"# A page"}],
			"errors":[{"url":"https://b.example","error":"timeout"}]}`))
	}))
	defer srv.Close()

	tool, err := NewFetch(WithAPIKey("k"), WithBaseURL(srv.URL))
	require.NoError(t, err)
	out, err := tool.Call(context.Background(), "read https://a.example\nhttps://b.example")
	require.NoError(t, err)
	assert.Contains(t, out, "# A page")
	assert.Contains(t, out, "Error: timeout")
}

func TestFetchLimits(t *testing.T) {
	t.Parallel()
	tool, err := NewFetch(WithAPIKey("k"), WithBaseURL("http://unused.invalid"))
	require.NoError(t, err)
	_, err = tool.Call(context.Background(), "")
	require.Error(t, err)
	many := ""
	for i := 0; i < 11; i++ {
		many += "https://x.example/ "
	}
	_, err = tool.Call(context.Background(), many)
	require.ErrorContains(t, err, "at most 10")
}

func TestSearchBaseURLWithQuery(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "1", r.URL.Query().Get("proxy"))
		assert.Equal(t, "q", r.URL.Query().Get("query"))
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	tool, err := NewSearch(WithAPIKey("k"), WithBaseURL(srv.URL+"?proxy=1"), WithHTTPClient(nil))
	require.NoError(t, err)
	_, err = tool.Call(context.Background(), "q")
	require.NoError(t, err)
}

func TestSearchErrorBodyTruncated(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, strings.Repeat("x", 5000), http.StatusInternalServerError)
	}))
	defer srv.Close()
	tool, err := NewSearch(WithAPIKey("k"), WithBaseURL(srv.URL))
	require.NoError(t, err)
	_, err = tool.Call(context.Background(), "q")
	require.Error(t, err)
	assert.Less(t, len(err.Error()), 600)
}

func TestSearchRedirectDropsAPIKey(t *testing.T) {
	t.Parallel()
	var gotKey string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer other.Close()
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, otherURL, http.StatusFound)
	}))
	defer srv.Close()
	tool, err := NewSearch(WithAPIKey("secret"), WithBaseURL(srv.URL))
	require.NoError(t, err)
	_, err = tool.Call(context.Background(), "q")
	require.NoError(t, err)
	assert.Empty(t, gotKey)
}

func TestFetchNoValidURL(t *testing.T) {
	t.Parallel()
	tool, err := NewFetch(WithAPIKey("k"), WithBaseURL("http://unused.invalid"))
	require.NoError(t, err)
	_, err = tool.Call(context.Background(), "please read example dot com")
	require.ErrorContains(t, err, "no http or https URL")
}
