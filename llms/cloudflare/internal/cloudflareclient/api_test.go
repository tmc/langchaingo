package cloudflareclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/internal/httprr"
)

func TestClient_GenerateContent(t *testing.T) {
	httprr.SkipIfNoCredentialsAndRecordingMissing(t, "CLOUDFLARE_API_KEY")

	rr := httprr.OpenForTest(t, http.DefaultTransport)
	defer rr.Close()

	if !rr.Recording() {
		t.Parallel()
	}

	ctx := context.Background()

	// Use test credentials when not recording
	accountID := "test-account-id"
	token := "test-api-token"
	baseURL := "https://api.cloudflare.com/client/v4/accounts"
	modelName := "test-model"

	// Use real credentials when recording
	if rr.Recording() {
		if id := os.Getenv("CLOUDFLARE_ACCOUNT_ID"); id != "" {
			accountID = id
		}
		if tok := os.Getenv("CLOUDFLARE_API_KEY"); tok != "" {
			token = tok
		}
		if model := os.Getenv("CLOUDFLARE_MODEL_NAME"); model != "" {
			modelName = model
		}
	}

	client := NewClient(rr.Client(), accountID, baseURL, token, modelName, "")

	t.Run("test generate content success", func(t *testing.T) {
		request := &GenerateContentRequest{
			Messages: []Message{
				{Role: "system", Content: "You are a helpful assistant."},
				{Role: "user", Content: "Hello, how are you?"},
			},
		}

		response, err := client.GenerateContent(ctx, request)
		if err != nil {
			t.Fatalf("GenerateContent() error = %v", err)
		}

		if response == nil {
			t.Fatal("GenerateContent() response is nil")
		}

		if response.Result.Response == "" {
			t.Error("GenerateContent() response is empty")
		}
	})

	t.Run("test generate content stream success", func(t *testing.T) {
		var chunks []string
		request := &GenerateContentRequest{
			Messages: []Message{
				{Role: "system", Content: "You are a helpful assistant."},
				{Role: "user", Content: "Count from 1 to 3"},
			},
			Stream: true,
			StreamingFunc: func(_ context.Context, chunk []byte) error {
				chunks = append(chunks, string(chunk))
				return nil
			},
		}

		response, err := client.GenerateContent(ctx, request)
		if err != nil {
			t.Fatalf("GenerateContent() streaming error = %v", err)
		}

		if response == nil {
			t.Fatal("GenerateContent() streaming response is nil")
		}

		// For streaming, we expect chunks to be collected
		if len(chunks) == 0 && rr.Recording() {
			t.Log("Warning: No streaming chunks received during recording")
		}
	})
}

// doerFunc adapts a function to the client's httpClient interface.
type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

// errReader yields initial data, then returns err on the subsequent Read.
type errReader struct {
	data *strings.Reader
	err  error
}

func (r *errReader) Read(p []byte) (int, error) {
	if r.data.Len() > 0 {
		return r.data.Read(p)
	}
	return 0, r.err
}

// A token whose text contains "[DONE]" (for example a model echoing the
// sentinel) must not terminate the stream; only a bare "data: [DONE]" does.
func TestClient_GenerateContentStreamDoneInText(t *testing.T) {
	t.Parallel()

	stream := "data: {\"response\":\"print \"}\n\n" +
		"data: {\"response\":\"[DONE] when \"}\n\n" +
		"data: {\"response\":\"finished\"}\n\n" +
		"data: [DONE]\n\n"
	client := NewClient(doerFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(stream)),
		}, nil
	}), "acct", "https://example.invalid", "token", "model", "")

	var got strings.Builder
	_, err := client.GenerateContent(context.Background(), &GenerateContentRequest{
		Stream: true,
		StreamingFunc: func(_ context.Context, chunk []byte) error {
			got.Write(chunk)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("GenerateContent() error = %v", err)
	}
	for _, want := range []string{"print ", "[DONE] when ", "finished"} {
		if !strings.Contains(got.String(), want) {
			t.Errorf("stream lost %q; received %s", want, got.String())
		}
	}
}

func TestClient_GenerateContentStreamTermination(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		stream     string
		wantChunks []string
	}{
		{
			name: "done substring inside token text",
			stream: "data: {\"response\":\"print \"}\n\n" +
				"data: {\"response\":\"[DONE] when \"}\n\n" +
				"data: {\"response\":\"finished\"}\n\n" +
				"data: [DONE]\n\n",
			wantChunks: []string{
				`{"response":"print "}`,
				`{"response":"[DONE] when "}`,
				`{"response":"finished"}`,
			},
		},
		{
			name: "exact done token inside json response",
			stream: "data: {\"response\":\"[DONE]\"}\n\n" +
				"data: {\"response\":\"!\"}\n\n" +
				"data: [DONE]\n\n",
			wantChunks: []string{
				`{"response":"[DONE]"}`,
				`{"response":"!"}`,
			},
		},
		{
			name: "bare done sentinel without data prefix stops trailing chunks",
			stream: "data: {\"response\":\"alpha\"}\n\n" +
				"[DONE]\n\n" +
				"data: {\"response\":\"ignored\"}\n\n",
			wantChunks: []string{
				`{"response":"alpha"}`,
			},
		},
		{
			name: "data done with surrounding whitespace and crlf",
			stream: "data: {\"response\":\"one\"}\r\n\r\n" +
				"data:   [DONE]  \r\n\r\n" +
				"data: {\"response\":\"after\"}\r\n\r\n",
			wantChunks: []string{
				`{"response":"one"}`,
			},
		},
		{
			name: "data done without space after colon",
			stream: "data:{\"response\":\"compact\"}\n\n" +
				"data:[DONE]\n\n" +
				"data:{\"response\":\"after\"}\n\n",
			wantChunks: []string{
				`{"response":"compact"}`,
			},
		},
		{
			name: "trailing chunks after data done ignored",
			stream: "data: {\"response\":\"first\"}\n\n" +
				"data: {\"response\":\"second\"}\n\n" +
				"data: [DONE]\n\n" +
				"data: {\"response\":\"trailing\"}\n\n",
			wantChunks: []string{
				`{"response":"first"}`,
				`{"response":"second"}`,
			},
		},
		{
			name: "eof without done sentinel completes cleanly",
			stream: "data: {\"response\":\"part1\"}\n\n" +
				"data: {\"response\":\"part2\"}\n\n",
			wantChunks: []string{
				`{"response":"part1"}`,
				`{"response":"part2"}`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tt.stream)
			}))
			defer srv.Close()

			client := NewClient(srv.Client(), "acct", srv.URL, "token", "model", "")
			var gotChunks []string
			resp, err := client.GenerateContent(context.Background(), &GenerateContentRequest{
				Messages: []Message{{Role: RoleTypeUser, Content: "hello"}},
				Stream:   true,
				StreamingFunc: func(_ context.Context, chunk []byte) error {
					gotChunks = append(gotChunks, string(chunk))
					return nil
				},
			})
			if err != nil {
				t.Fatalf("GenerateContent() error = %v", err)
			}
			if resp == nil {
				t.Fatal("GenerateContent() response = nil, want non-nil")
			}
			if !reflect.DeepEqual(gotChunks, tt.wantChunks) {
				t.Errorf("chunks = %#v, want %#v", gotChunks, tt.wantChunks)
			}
		})
	}
}

func TestClient_GenerateContentStreamErrors(t *testing.T) {
	t.Parallel()

	errStop := errors.New("stop streaming")
	errBrokenStream := errors.New("stream reset")

	t.Run("malformed json chunk returns error", func(t *testing.T) {
		t.Parallel()

		stream := "data: {\"response\":\"ok\"}\n\n" +
			"data: {not-valid-json\n\n" +
			"data: [DONE]\n\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, stream)
		}))
		defer srv.Close()

		client := NewClient(srv.Client(), "acct", srv.URL, "token", "model", "")
		var gotChunks []string
		resp, err := client.GenerateContent(context.Background(), &GenerateContentRequest{
			Stream: true,
			StreamingFunc: func(_ context.Context, chunk []byte) error {
				gotChunks = append(gotChunks, string(chunk))
				return nil
			},
		})
		if err == nil {
			t.Fatal("GenerateContent() error = nil, want JSON unmarshal error")
		}
		if resp != nil {
			t.Errorf("GenerateContent() response = %#v, want nil on error", resp)
		}
		wantChunks := []string{`{"response":"ok"}`}
		if !reflect.DeepEqual(gotChunks, wantChunks) {
			t.Errorf("chunks = %#v, want %#v", gotChunks, wantChunks)
		}
	})

	t.Run("malformed done line with trailing text returns error", func(t *testing.T) {
		t.Parallel()

		stream := "data: {\"response\":\"ok\"}\n\n" +
			"data: [DONE] trailing\n\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, stream)
		}))
		defer srv.Close()

		client := NewClient(srv.Client(), "acct", srv.URL, "token", "model", "")
		var gotChunks []string
		resp, err := client.GenerateContent(context.Background(), &GenerateContentRequest{
			Stream: true,
			StreamingFunc: func(_ context.Context, chunk []byte) error {
				gotChunks = append(gotChunks, string(chunk))
				return nil
			},
		})
		if err == nil {
			t.Fatal("GenerateContent() error = nil, want error for non-bare [DONE] line")
		}
		if resp != nil {
			t.Errorf("GenerateContent() response = %#v, want nil on error", resp)
		}
		wantChunks := []string{`{"response":"ok"}`}
		if !reflect.DeepEqual(gotChunks, wantChunks) {
			t.Errorf("chunks = %#v, want %#v", gotChunks, wantChunks)
		}
	})

	t.Run("streaming callback error aborts remaining chunks", func(t *testing.T) {
		t.Parallel()

		stream := "data: {\"response\":\"first\"}\n\n" +
			"data: {\"response\":\"second\"}\n\n" +
			"data: {\"response\":\"third\"}\n\n" +
			"data: [DONE]\n\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, stream)
		}))
		defer srv.Close()

		client := NewClient(srv.Client(), "acct", srv.URL, "token", "model", "")
		var gotChunks []string
		resp, err := client.GenerateContent(context.Background(), &GenerateContentRequest{
			Stream: true,
			StreamingFunc: func(_ context.Context, chunk []byte) error {
				gotChunks = append(gotChunks, string(chunk))
				if len(gotChunks) == 2 {
					return errStop
				}
				return nil
			},
		})
		if !errors.Is(err, errStop) {
			t.Fatalf("GenerateContent() error = %v, want %v", err, errStop)
		}
		if resp != nil {
			t.Errorf("GenerateContent() response = %#v, want nil on error", resp)
		}
		wantChunks := []string{`{"response":"first"}`, `{"response":"second"}`}
		if !reflect.DeepEqual(gotChunks, wantChunks) {
			t.Errorf("chunks = %#v, want %#v", gotChunks, wantChunks)
		}
	})

	t.Run("mid-stream reader error is propagated", func(t *testing.T) {
		t.Parallel()

		client := NewClient(doerFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(&errReader{
					data: strings.NewReader("data: {\"response\":\"partial\"}\n\n"),
					err:  errBrokenStream,
				}),
			}, nil
		}), "acct", "https://example.invalid", "token", "model", "")

		var gotChunks []string
		resp, err := client.GenerateContent(context.Background(), &GenerateContentRequest{
			Stream: true,
			StreamingFunc: func(_ context.Context, chunk []byte) error {
				gotChunks = append(gotChunks, string(chunk))
				return nil
			},
		})
		if !errors.Is(err, errBrokenStream) {
			t.Fatalf("GenerateContent() error = %v, want %v", err, errBrokenStream)
		}
		if resp != nil {
			t.Errorf("GenerateContent() response = %#v, want nil on error", resp)
		}
		wantChunks := []string{`{"response":"partial"}`}
		if !reflect.DeepEqual(gotChunks, wantChunks) {
			t.Errorf("chunks = %#v, want %#v", gotChunks, wantChunks)
		}
	})
}

func TestClient_GenerateContentStreamContextCancellation(t *testing.T) {
	t.Parallel()

	t.Run("already canceled context", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"response\":\"never\"}\n\ndata: [DONE]\n\n")
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		client := NewClient(srv.Client(), "acct", srv.URL, "token", "model", "")
		var called int
		resp, err := client.GenerateContent(ctx, &GenerateContentRequest{
			Stream: true,
			StreamingFunc: func(_ context.Context, _ []byte) error {
				called++
				return nil
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("GenerateContent() error = %v, want %v", err, context.Canceled)
		}
		if resp != nil {
			t.Errorf("GenerateContent() response = %#v, want nil", resp)
		}
		if called != 0 {
			t.Errorf("StreamingFunc called %d times, want 0", called)
		}
	})

	t.Run("canceled mid-stream while waiting for next chunk", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "data: {\"response\":\"first\"}\n\n")
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			<-r.Context().Done()
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		client := NewClient(srv.Client(), "acct", srv.URL, "token", "model", "")
		var gotChunks []string
		resp, err := client.GenerateContent(ctx, &GenerateContentRequest{
			Stream: true,
			StreamingFunc: func(_ context.Context, chunk []byte) error {
				gotChunks = append(gotChunks, string(chunk))
				cancel()
				return nil
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("GenerateContent() error = %v, want %v", err, context.Canceled)
		}
		if resp != nil {
			t.Errorf("GenerateContent() response = %#v, want nil", resp)
		}
		wantChunks := []string{`{"response":"first"}`}
		if !reflect.DeepEqual(gotChunks, wantChunks) {
			t.Errorf("chunks = %#v, want %#v", gotChunks, wantChunks)
		}
	})

	t.Run("canceled inside streaming callback returning ctx.Err", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"response\":\"one\"}\n\ndata: {\"response\":\"two\"}\n\ndata: [DONE]\n\n")
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		client := NewClient(srv.Client(), "acct", srv.URL, "token", "model", "")
		var gotChunks []string
		resp, err := client.GenerateContent(ctx, &GenerateContentRequest{
			Stream: true,
			StreamingFunc: func(cbCtx context.Context, chunk []byte) error {
				gotChunks = append(gotChunks, string(chunk))
				cancel()
				return cbCtx.Err()
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("GenerateContent() error = %v, want %v", err, context.Canceled)
		}
		if resp != nil {
			t.Errorf("GenerateContent() response = %#v, want nil", resp)
		}
		wantChunks := []string{`{"response":"one"}`}
		if !reflect.DeepEqual(gotChunks, wantChunks) {
			t.Errorf("chunks = %#v, want %#v", gotChunks, wantChunks)
		}
	})
}

func BenchmarkClient_GenerateContentStream(b *testing.B) {
	var sb strings.Builder
	for i := range 64 {
		fmt.Fprintf(&sb, "data: {\"response\":\"chunk-%d \"}\n\n", i)
	}
	sb.WriteString("data: [DONE]\n\n")
	payload := sb.String()

	client := NewClient(doerFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(payload)),
		}, nil
	}), "acct", "https://example.invalid", "token", "model", "")

	req := &GenerateContentRequest{
		Messages: []Message{{Role: RoleTypeUser, Content: "bench"}},
		Stream:   true,
		StreamingFunc: func(_ context.Context, _ []byte) error {
			return nil
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := client.GenerateContent(context.Background(), req); err != nil {
			b.Fatalf("GenerateContent() error = %v", err)
		}
	}
}
