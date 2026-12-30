package googleai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestStreamingCallbackError(t *testing.T) {
	wantErr := errors.New("stop streaming")
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`[
				{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}]},
				{"candidates":[{"content":{"parts":[{"text":"two"}],"role":"model"},"finishReason":1}]}
			]`)),
		}, nil
	})}

	model, err := New(context.Background(), WithRest(), WithAPIKey("test-key"), WithHTTPClient(client))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = model.Close() })

	response, err := model.GenerateContent(context.Background(), []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
	}, llms.WithStreamingFunc(func(context.Context, []byte) error {
		return wantErr
	}))
	if !errors.Is(err, wantErr) {
		t.Fatalf("GenerateContent error = %v, want %v", err, wantErr)
	}
	if response != nil {
		t.Fatalf("GenerateContent response = %#v, want nil", response)
	}
}

// Gemini repeats usageMetadata in every chunk with the totals so far, and can
// send the finish reason in a last chunk that has no content.
func TestStreamedResponseFinalChunk(t *testing.T) {
	t.Parallel()
	const (
		first = `{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":1,"totalTokenCount":5}}`
		stop = `{"candidates":[{"content":{"parts":[{"text":" two"}],"role":"model"},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":57,"totalTokenCount":61}}`
		noContent = `{"candidates":[{"finishReason":"MAX_TOKENS"}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":100,"totalTokenCount":104}}`
		noUsage   = `{"candidates":[{"content":{"parts":[{"text":" two"}],"role":"model"},"finishReason":"STOP"}]}`
		onlyUsage = `{"candidates":[{}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":58,"totalTokenCount":62}}`
	)
	human := llms.TextParts(llms.ChatMessageTypeHuman, "hello")
	system := llms.TextParts(llms.ChatMessageTypeSystem, "be brief")
	stream := llms.WithStreamingFunc(func(context.Context, []byte) error { return nil })

	tests := []struct {
		name       string
		chunks     []string
		messages   []llms.MessageContent
		options    []llms.CallOption
		wantText   string
		wantStop   string
		wantOutput int32
		wantTotal  int32
	}{
		{"streaming", []string{first, stop}, []llms.MessageContent{human}, []llms.CallOption{stream}, "one two", "FinishReasonStop", 57, 61},
		{"streaming with system message", []string{first, stop}, []llms.MessageContent{system, human}, []llms.CallOption{stream}, "one two", "FinishReasonStop", 57, 61},
		{"streaming, last chunk without content", []string{first, noContent}, []llms.MessageContent{human}, []llms.CallOption{stream}, "one", "FinishReasonMaxTokens", 100, 104},
		{"streaming, last chunk without usage", []string{first, noUsage}, []llms.MessageContent{human}, []llms.CallOption{stream}, "one two", "FinishReasonStop", 1, 5},
		{"streaming, last chunk with only usage", []string{first, stop, onlyUsage}, []llms.MessageContent{human}, []llms.CallOption{stream}, "one two", "FinishReasonStop", 58, 62},
		// Without a StreamingFunc, a request with a system message or history
		// still reads the reply from a stream.
		{"system message", []string{first, stop}, []llms.MessageContent{system, human}, nil, "one two", "FinishReasonStop", 57, 61},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader("[" + strings.Join(tt.chunks, ",") + "]")),
				}, nil
			})}
			model, err := New(context.Background(), WithRest(), WithAPIKey("test-key"), WithHTTPClient(client))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = model.Close() })

			response, err := model.GenerateContent(context.Background(), tt.messages, tt.options...)
			if err != nil {
				t.Fatal(err)
			}
			choice := response.Choices[0]
			if choice.Content != tt.wantText {
				t.Errorf("Content = %q, want %q", choice.Content, tt.wantText)
			}
			if choice.StopReason != tt.wantStop {
				t.Errorf("StopReason = %q, want %q", choice.StopReason, tt.wantStop)
			}
			if got := choice.GenerationInfo["output_tokens"]; got != tt.wantOutput {
				t.Errorf("output_tokens = %v, want %d", got, tt.wantOutput)
			}
			if got := choice.GenerationInfo["TotalTokens"]; got != tt.wantTotal {
				t.Errorf("TotalTokens = %v, want %d", got, tt.wantTotal)
			}
		})
	}
}
