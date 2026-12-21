package tinyfish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/httputil"
	"github.com/tmc/langchaingo/tools"
)

const (
	defaultSearchURL = "https://api.search.tinyfish.ai"
	defaultFetchURL  = "https://api.fetch.tinyfish.ai"
	clientName       = "langchaingo"
	maxFetchURLs     = 10
	maxErrorBody     = 512
)

// ErrMissingAPIKey is returned when no API key is set.
var ErrMissingAPIKey = errors.New("tinyfish: TINYFISH_API_KEY not set")

// Option configures a TinyFish tool.
type Option func(*options)

type options struct {
	apiKey         string
	baseURL        string
	httpClient     *http.Client
	maxResults     int
	location       string
	language       string
	includeDomains []string
	excludeDomains []string
}

// WithAPIKey sets the API key. It defaults to the TINYFISH_API_KEY environment variable.
func WithAPIKey(apiKey string) Option {
	return func(o *options) { o.apiKey = apiKey }
}

// WithBaseURL overrides the API endpoint.
func WithBaseURL(baseURL string) Option {
	return func(o *options) { o.baseURL = baseURL }
}

// WithHTTPClient sets the HTTP client.
func WithHTTPClient(client *http.Client) Option {
	return func(o *options) { o.httpClient = client }
}

// WithMaxResults limits how many search results are returned to the model.
func WithMaxResults(n int) Option {
	return func(o *options) { o.maxResults = n }
}

// WithLocation sets a two-letter country code for search results, such as "US".
func WithLocation(location string) Option {
	return func(o *options) { o.location = location }
}

// WithLanguage sets a language code for search results, such as "en".
func WithLanguage(language string) Option {
	return func(o *options) { o.language = language }
}

// WithIncludeDomains restricts search results to these domains.
func WithIncludeDomains(domains ...string) Option {
	return func(o *options) { o.includeDomains = domains }
}

// WithExcludeDomains removes these domains from search results.
func WithExcludeDomains(domains ...string) Option {
	return func(o *options) { o.excludeDomains = domains }
}

func newOptions(defaultURL string, opts []Option) (*options, error) {
	o := &options{
		apiKey:     os.Getenv("TINYFISH_API_KEY"),
		baseURL:    defaultURL,
		httpClient: httputil.DefaultClient,
		maxResults: 5,
	}
	for _, opt := range opts {
		opt(o)
	}
	if o.apiKey == "" {
		return nil, ErrMissingAPIKey
	}
	if o.httpClient == nil {
		o.httpClient = httputil.DefaultClient
	}
	return o, nil
}

func (o *options) do(req *http.Request) ([]byte, error) {
	req.Header.Set("X-API-Key", o.apiKey)
	req.Header.Set("X-TF-Client-Name", clientName)
	req.Header.Set("Accept", "application/json")
	resp, err := o.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		if len(body) > maxErrorBody {
			body = body[:maxErrorBody]
		}
		return nil, fmt.Errorf("tinyfish: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// Search is a tool that searches the web with TinyFish Search.
type Search struct {
	opts             *options
	CallbacksHandler callbacks.Handler
}

var _ tools.Tool = (*Search)(nil)

// NewSearch creates a TinyFish Search tool.
func NewSearch(opts ...Option) (*Search, error) {
	o, err := newOptions(defaultSearchURL, opts)
	if err != nil {
		return nil, err
	}
	return &Search{opts: o}, nil
}

// Name returns the name of the tool.
func (t *Search) Name() string { return "tinyfish_search" }

// Description returns a description of the tool.
func (t *Search) Description() string {
	return "Searches the live web and returns ranked results with title, URL, snippet and date. " +
		"Use it for current information or to find pages to read. The input is a search query."
}

type searchResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Snippet string `json:"snippet"`
		Date    string `json:"date"`
	} `json:"results"`
}

// Call runs a search and returns the results as text.
func (t *Search) Call(ctx context.Context, input string) (string, error) {
	if t.CallbacksHandler != nil {
		t.CallbacksHandler.HandleToolStart(ctx, input)
	}
	out, err := t.search(ctx, strings.TrimSpace(input))
	if err != nil {
		if t.CallbacksHandler != nil {
			t.CallbacksHandler.HandleToolError(ctx, err)
		}
		return "", err
	}
	if t.CallbacksHandler != nil {
		t.CallbacksHandler.HandleToolEnd(ctx, out)
	}
	return out, nil
}

func (t *Search) search(ctx context.Context, query string) (string, error) {
	if query == "" {
		return "", errors.New("tinyfish: empty search query")
	}
	u, err := url.Parse(t.opts.baseURL)
	if err != nil {
		return "", fmt.Errorf("tinyfish: parsing base URL: %w", err)
	}
	q := u.Query()
	q.Set("query", query)
	if t.opts.location != "" {
		q.Set("location", t.opts.location)
	}
	if t.opts.language != "" {
		q.Set("language", t.opts.language)
	}
	if len(t.opts.includeDomains) > 0 {
		q.Set("include_domains", strings.Join(t.opts.includeDomains, ","))
	}
	if len(t.opts.excludeDomains) > 0 {
		q.Set("exclude_domains", strings.Join(t.opts.excludeDomains, ","))
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	body, err := t.opts.do(req)
	if err != nil {
		return "", err
	}
	var resp searchResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("tinyfish: decoding search response: %w", err)
	}
	if len(resp.Results) == 0 {
		return "No results found.", nil
	}
	var b strings.Builder
	for i, r := range resp.Results {
		if t.opts.maxResults > 0 && i >= t.opts.maxResults {
			break
		}
		fmt.Fprintf(&b, "Title: %s\nURL: %s\n", r.Title, r.URL)
		if r.Date != "" {
			fmt.Fprintf(&b, "Date: %s\n", r.Date)
		}
		fmt.Fprintf(&b, "Snippet: %s\n\n", r.Snippet)
	}
	return strings.TrimSpace(b.String()), nil
}

// Fetch is a tool that reads web pages with TinyFish Fetch.
type Fetch struct {
	opts             *options
	CallbacksHandler callbacks.Handler
}

var _ tools.Tool = (*Fetch)(nil)

// NewFetch creates a TinyFish Fetch tool.
func NewFetch(opts ...Option) (*Fetch, error) {
	o, err := newOptions(defaultFetchURL, opts)
	if err != nil {
		return nil, err
	}
	return &Fetch{opts: o}, nil
}

// Name returns the name of the tool.
func (t *Fetch) Name() string { return "tinyfish_fetch" }

// Description returns a description of the tool.
func (t *Fetch) Description() string {
	return "Reads web pages and returns their main text as Markdown, rendering JavaScript when needed. " +
		"The input is one URL, or up to 10 URLs separated by new lines or spaces."
}

type fetchResponse struct {
	Results []struct {
		URL   string `json:"url"`
		Title string `json:"title"`
		Text  string `json:"text"`
	} `json:"results"`
	Errors []struct {
		URL   string `json:"url"`
		Error string `json:"error"`
	} `json:"errors"`
}

// Call fetches the URLs in input and returns their text.
func (t *Fetch) Call(ctx context.Context, input string) (string, error) {
	if t.CallbacksHandler != nil {
		t.CallbacksHandler.HandleToolStart(ctx, input)
	}
	out, err := t.fetch(ctx, input)
	if err != nil {
		if t.CallbacksHandler != nil {
			t.CallbacksHandler.HandleToolError(ctx, err)
		}
		return "", err
	}
	if t.CallbacksHandler != nil {
		t.CallbacksHandler.HandleToolEnd(ctx, out)
	}
	return out, nil
}

func (t *Fetch) fetch(ctx context.Context, input string) (string, error) {
	var urls []string
	for _, f := range strings.Fields(input) {
		if u, err := url.Parse(f); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			urls = append(urls, f)
		}
	}
	if len(urls) == 0 {
		return "", errors.New("tinyfish: no http or https URL given")
	}
	if len(urls) > maxFetchURLs {
		return "", fmt.Errorf("tinyfish: at most %d URLs per call, got %d", maxFetchURLs, len(urls))
	}
	payload, err := json.Marshal(map[string]any{"urls": urls, "format": "markdown"})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.opts.baseURL, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	body, err := t.opts.do(req)
	if err != nil {
		return "", err
	}
	var resp fetchResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("tinyfish: decoding fetch response: %w", err)
	}
	var b strings.Builder
	for _, r := range resp.Results {
		fmt.Fprintf(&b, "URL: %s\nTitle: %s\n\n%s\n\n", r.URL, r.Title, r.Text)
	}
	for _, e := range resp.Errors {
		fmt.Fprintf(&b, "URL: %s\nError: %s\n\n", e.URL, e.Error)
	}
	if b.Len() == 0 {
		return "No content returned.", nil
	}
	return strings.TrimSpace(b.String()), nil
}
