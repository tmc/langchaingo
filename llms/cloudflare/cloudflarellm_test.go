package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/cloudflare/internal/cloudflareclient"
)

func TestNew(t *testing.T) {
	tests := []struct {
		name    string
		opts    []Option
		wantErr bool
	}{
		{
			name: "basic initialization",
			opts: []Option{
				WithToken("test-token"),
				WithAccountID("test-account-id"),
				WithModel("test-model"),
			},
			wantErr: false,
		},
		{
			name: "with custom http client",
			opts: []Option{
				WithToken("test-token"),
				WithAccountID("test-account-id"),
				WithModel("test-model"),
				WithHTTPClient(&http.Client{}),
			},
			wantErr: false,
		},
		{
			name: "with system message",
			opts: []Option{
				WithToken("test-token"),
				WithAccountID("test-account-id"),
				WithModel("test-model"),
				WithSystemPrompt("You are a helpful assistant"),
			},
			wantErr: false,
		},
		{
			name: "with embedding model",
			opts: []Option{
				WithToken("test-token"),
				WithAccountID("test-account-id"),
				WithModel("test-model"),
				WithEmbeddingModel("test-embedding-model"),
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			llm, err := New(tt.opts...)
			if (err != nil) != tt.wantErr {
				t.Errorf("New() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && llm == nil {
				t.Error("New() returned nil LLM without error")
			}
		})
	}
}

func TestNewWithServerURL(t *testing.T) {
	// Test with valid URL
	validURL, _ := url.Parse("https://custom.cloudflare.com")
	llm, err := New(
		WithToken("test-token"),
		WithAccountID("test-account-id"),
		WithModel("test-model"),
		WithCloudflareServerURL(validURL),
	)
	if err != nil {
		t.Errorf("New() with valid URL error = %v", err)
	}
	if llm == nil {
		t.Error("New() returned nil LLM")
	}
}

func TestTypeToRole(t *testing.T) {
	tests := []struct {
		name     string
		typ      llms.ChatMessageType
		expected cloudflareclient.Role
	}{
		{
			name:     "system message",
			typ:      llms.ChatMessageTypeSystem,
			expected: cloudflareclient.RoleSystem,
		},
		{
			name:     "AI message",
			typ:      llms.ChatMessageTypeAI,
			expected: cloudflareclient.RoleAssistant,
		},
		{
			name:     "human message",
			typ:      llms.ChatMessageTypeHuman,
			expected: cloudflareclient.RoleTypeUser,
		},
		{
			name:     "generic message",
			typ:      llms.ChatMessageTypeGeneric,
			expected: cloudflareclient.RoleTypeUser,
		},
		{
			name:     "function message",
			typ:      llms.ChatMessageTypeFunction,
			expected: "function",
		},
		{
			name:     "tool message",
			typ:      llms.ChatMessageTypeTool,
			expected: "tool",
		},
		{
			name:     "unknown type",
			typ:      llms.ChatMessageType("unknown"),
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := typeToRole(tt.typ)
			if result != tt.expected {
				t.Errorf("typeToRole(%v) = %v, want %v", tt.typ, result, tt.expected)
			}
		})
	}
}

func TestGenerateContentErrors(t *testing.T) {
	llm, _ := New(
		WithToken("test-token"),
		WithAccountID("test-account-id"),
		WithModel("test-model"),
	)

	ctx := context.Background()

	tests := []struct {
		name     string
		messages []llms.MessageContent
		wantErr  string
	}{
		{
			name: "multiple text parts",
			messages: []llms.MessageContent{
				{
					Role: llms.ChatMessageTypeHuman,
					Parts: []llms.ContentPart{
						llms.TextContent{Text: "First text"},
						llms.TextContent{Text: "Second text"},
					},
				},
			},
			wantErr: "expecting a single Text content",
		},
		{
			name: "binary content not supported",
			messages: []llms.MessageContent{
				{
					Role: llms.ChatMessageTypeHuman,
					Parts: []llms.ContentPart{
						llms.BinaryContent{Data: []byte("data"), MIMEType: "image/png"},
					},
				},
			},
			wantErr: "only supports Text right now",
		},
		{
			name: "unsupported content type",
			messages: []llms.MessageContent{
				{
					Role: llms.ChatMessageTypeHuman,
					Parts: []llms.ContentPart{
						llms.ToolCall{ID: "test", Type: "function"},
					},
				},
			},
			wantErr: "only supports Text right now",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := llm.GenerateContent(ctx, tt.messages)
			if err == nil {
				t.Error("GenerateContent() expected error but got nil")
				return
			}
			if err.Error() != tt.wantErr {
				t.Errorf("GenerateContent() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestCall(t *testing.T) {
	// Create a test server that returns a successful response
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := `{
			"result": {
				"response": "Hello! How can I help you today?"
			},
			"success": true,
			"errors": [],
			"messages": []
		}`
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(response))
		assert.NoError(t, err)
	}))
	defer server.Close()

	serverURL, _ := url.Parse(server.URL)
	llm, _ := New(
		WithToken("test-token"),
		WithAccountID("test-account-id"),
		WithModel("test-model"),
		WithCloudflareServerURL(serverURL),
	)

	result, err := llm.Call(context.Background(), "Hello")
	if err != nil {
		t.Errorf("Call() error = %v", err)
	}
	if result != "Hello! How can I help you today?" {
		t.Errorf("Call() result = %v, want %v", result, "Hello! How can I help you today?")
	}
}

func TestCreateEmbedding(t *testing.T) {
	tests := []struct {
		name           string
		serverResponse string
		inputTexts     []string
		wantErr        error
		checkEmbedding bool
	}{
		{
			name: "successful embedding",
			serverResponse: `{
				"result": {
					"data": [[0.1, 0.2, 0.3], [0.4, 0.5, 0.6]]
				},
				"success": true
			}`,
			inputTexts:     []string{"text1", "text2"},
			wantErr:        nil,
			checkEmbedding: true,
		},
		{
			name: "empty response",
			serverResponse: `{
				"result": {
					"data": []
				},
				"success": true
			}`,
			inputTexts: []string{"text1"},
			wantErr:    ErrEmptyResponse,
		},
		{
			name: "incomplete embedding",
			serverResponse: `{
				"result": {
					"data": [[0.1, 0.2, 0.3]]
				},
				"success": true
			}`,
			inputTexts: []string{"text1", "text2"},
			wantErr:    ErrIncompleteEmbedding,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, err := w.Write([]byte(tt.serverResponse))
				assert.NoError(t, err)
			}))
			defer server.Close()

			serverURL, _ := url.Parse(server.URL)
			llm, _ := New(
				WithToken("test-token"),
				WithAccountID("test-account-id"),
				WithModel("test-model"),
				WithEmbeddingModel("test-embedding-model"),
				WithCloudflareServerURL(serverURL),
			)

			embeddings, err := llm.CreateEmbedding(context.Background(), tt.inputTexts)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("CreateEmbedding() error = %v, wantErr %v", err, tt.wantErr)
			}

			if tt.checkEmbedding && len(embeddings) != len(tt.inputTexts) {
				t.Errorf("CreateEmbedding() returned %d embeddings, want %d", len(embeddings), len(tt.inputTexts))
			}
		})
	}
}

func TestGenerateContentWithSystemPrompt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := `{
			"result": {
				"response": "I am a helpful assistant. How can I help you?"
			},
			"success": true,
			"errors": [],
			"messages": []
		}`
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(response))
		assert.NoError(t, err)
	}))
	defer server.Close()

	serverURL, _ := url.Parse(server.URL)
	llm, _ := New(
		WithToken("test-token"),
		WithAccountID("test-account-id"),
		WithModel("test-model"),
		WithCloudflareServerURL(serverURL),
		WithSystemPrompt("You are a helpful assistant"),
	)

	messages := []llms.MessageContent{
		{
			Role: llms.ChatMessageTypeHuman,
			Parts: []llms.ContentPart{
				llms.TextContent{Text: "Hello"},
			},
		},
	}

	resp, err := llm.GenerateContent(context.Background(), messages)
	if err != nil {
		t.Errorf("GenerateContent() error = %v", err)
	}
	if resp == nil || len(resp.Choices) == 0 {
		t.Error("GenerateContent() returned empty response")
	}
}

func TestGenerateContentWithErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := `{
			"result": {
				"response": ""
			},
			"success": false,
			"errors": [
				{"message": "Invalid API key"},
				{"message": "Rate limit exceeded"}
			],
			"messages": []
		}`
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(response))
		assert.NoError(t, err)
	}))
	defer server.Close()

	serverURL, _ := url.Parse(server.URL)
	llm, _ := New(
		WithToken("test-token"),
		WithAccountID("test-account-id"),
		WithModel("test-model"),
		WithCloudflareServerURL(serverURL),
	)

	messages := []llms.MessageContent{
		{
			Role: llms.ChatMessageTypeHuman,
			Parts: []llms.ContentPart{
				llms.TextContent{Text: "Hello"},
			},
		},
	}

	_, err := llm.GenerateContent(context.Background(), messages)
	if err == nil {
		t.Error("GenerateContent() expected error but got nil")
	}
	// The error should contain the first error message
	if err.Error() != "Invalid API key" {
		t.Errorf("GenerateContent() error = %v, want error containing 'Invalid API key'", err)
	}
}

type recordingCallbacks struct {
	callbacks.SimpleHandler
	events *[]string
}

func (r recordingCallbacks) HandleLLMGenerateContentStart(_ context.Context, _ []llms.MessageContent) {
	*r.events = append(*r.events, "start")
}

func (r recordingCallbacks) HandleLLMGenerateContentEnd(_ context.Context, _ *llms.ContentResponse) {
	*r.events = append(*r.events, "end")
}

func TestGenerateContentStreamingOrderAndDoneToken(t *testing.T) {
	t.Parallel()

	stream := "data: {\"response\":\"print \"}\n\n" +
		"data: {\"response\":\"[DONE] when \"}\n\n" +
		"data: {\"response\":\"finished\"}\n\n" +
		"data: [DONE]\n\n" +
		"data: {\"response\":\"trailing\"}\n\n"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, stream)
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}

	llm, err := New(
		WithToken("test-token"),
		WithAccountID("test-account-id"),
		WithModel("test-model"),
		WithCloudflareServerURL(serverURL),
		WithHTTPClient(server.Client()),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	var events []string
	llm.CallbacksHandler = recordingCallbacks{events: &events}

	messages := []llms.MessageContent{
		{
			Role:  llms.ChatMessageTypeHuman,
			Parts: []llms.ContentPart{llms.TextContent{Text: "Explain SSE"}},
		},
	}

	resp, err := llm.GenerateContent(
		context.Background(),
		messages,
		llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
			events = append(events, "chunk:"+string(chunk))
			return nil
		}),
	)
	if err != nil {
		t.Fatalf("GenerateContent() error = %v", err)
	}
	if resp == nil || len(resp.Choices) != 1 {
		t.Fatalf("GenerateContent() response = %#v, want 1 choice", resp)
	}
	if resp.Choices[0].Content != "" {
		t.Errorf("Choices[0].Content = %q, want empty string under existing streaming contract", resp.Choices[0].Content)
	}

	wantEvents := []string{
		"start",
		`chunk:{"response":"print "}`,
		`chunk:{"response":"[DONE] when "}`,
		`chunk:{"response":"finished"}`,
		"end",
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Errorf("events = %#v, want %#v", events, wantEvents)
	}
}

func TestGenerateContentStreamingErrorsSkipEndCallback(t *testing.T) {
	t.Parallel()

	errCallback := errors.New("callback failed")

	tests := []struct {
		name       string
		stream     string
		chunkErr   error
		wantErrIs  error
		wantEvents []string
	}{
		{
			name:   "malformed json chunk",
			stream: "data: {\"response\":\"ok\"}\n\ndata: {bad\n\ndata: [DONE]\n\n",
			wantEvents: []string{
				"start",
				`chunk:{"response":"ok"}`,
			},
		},
		{
			name:      "streaming callback error",
			stream:    "data: {\"response\":\"ok\"}\n\ndata: {\"response\":\"second\"}\n\ndata: [DONE]\n\n",
			chunkErr:  errCallback,
			wantErrIs: errCallback,
			wantEvents: []string{
				"start",
				`chunk:{"response":"ok"}`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, tt.stream)
			}))
			defer server.Close()

			serverURL, err := url.Parse(server.URL)
			if err != nil {
				t.Fatalf("url.Parse() error = %v", err)
			}

			llm, err := New(
				WithToken("test-token"),
				WithAccountID("test-account-id"),
				WithModel("test-model"),
				WithCloudflareServerURL(serverURL),
				WithHTTPClient(server.Client()),
			)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			var events []string
			llm.CallbacksHandler = recordingCallbacks{events: &events}

			messages := []llms.MessageContent{
				{
					Role:  llms.ChatMessageTypeHuman,
					Parts: []llms.ContentPart{llms.TextContent{Text: "Hello"}},
				},
			}

			resp, err := llm.GenerateContent(
				context.Background(),
				messages,
				llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
					events = append(events, "chunk:"+string(chunk))
					return tt.chunkErr
				}),
			)
			if err == nil {
				t.Fatal("GenerateContent() error = nil, want error")
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Errorf("GenerateContent() error = %v, want %v", err, tt.wantErrIs)
			}
			if resp != nil {
				t.Errorf("GenerateContent() response = %#v, want nil", resp)
			}
			if !reflect.DeepEqual(events, tt.wantEvents) {
				t.Errorf("events = %#v, want %#v", events, tt.wantEvents)
			}
		})
	}
}

func TestGenerateContentStreamingContextCancel(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "data: {\"response\":\"first\"}\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}

	llm, err := New(
		WithToken("test-token"),
		WithAccountID("test-account-id"),
		WithModel("test-model"),
		WithCloudflareServerURL(serverURL),
		WithHTTPClient(server.Client()),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	var events []string
	llm.CallbacksHandler = recordingCallbacks{events: &events}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	messages := []llms.MessageContent{
		{
			Role:  llms.ChatMessageTypeHuman,
			Parts: []llms.ContentPart{llms.TextContent{Text: "Stream"}},
		},
	}

	resp, err := llm.GenerateContent(
		ctx,
		messages,
		llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
			events = append(events, "chunk:"+string(chunk))
			cancel()
			return nil
		}),
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GenerateContent() error = %v, want %v", err, context.Canceled)
	}
	if resp != nil {
		t.Errorf("GenerateContent() response = %#v, want nil", resp)
	}
	wantEvents := []string{"start", `chunk:{"response":"first"}`}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Errorf("events = %#v, want %#v", events, wantEvents)
	}
}
