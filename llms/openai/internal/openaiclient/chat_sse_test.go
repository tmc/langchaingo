package openaiclient

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestParseStreamingChatResponse_SSEComments(t *testing.T) {
	ctx := context.Background()
	t.Parallel()

	// Test the key SSE comment patterns
	testCases := []struct {
		name            string
		body            string
		expectedContent string
	}{
		{
			name: "openrouter_comments",
			body: `data: {"id":"1","object":"chat.completion.chunk","created":1234567890,"model":"test","choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]}
: OPENROUTER PROCESSING
: OPENROUTER PROCESSING
data: {"id":"1","object":"chat.completion.chunk","created":1234567890,"model":"test","choices":[{"index":0,"delta":{"content":" World"},"finish_reason":null}]}
data: {"id":"1","object":"chat.completion.chunk","created":1234567890,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}
data: [DONE]`,
			expectedContent: "Hello World",
		},
		{
			name: "comments_without_space",
			body: `data: {"id":"1","object":"chat.completion.chunk","created":1234567890,"model":"test","choices":[{"index":0,"delta":{"content":"Test"},"finish_reason":null}]}
:comment-without-space
data: {"id":"1","object":"chat.completion.chunk","created":1234567890,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}
data: [DONE]`,
			expectedContent: "Test",
		},
		{
			name: "other_sse_fields",
			body: `event: message
id: 12345
data: {"id":"1","object":"chat.completion.chunk","created":1234567890,"model":"test","choices":[{"index":0,"delta":{"content":"Data"},"finish_reason":null}]}
retry: 1000
data: {"id":"1","object":"chat.completion.chunk","created":1234567890,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}
data: [DONE]`,
			expectedContent: "Data",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(tc.body)),
			}

			req := &ChatRequest{
				StreamingFunc: func(_ context.Context, _ []byte) error {
					return nil
				},
			}

			resp, err := parseStreamingChatResponse(ctx, r, req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp == nil {
				t.Fatal("response should not be nil")
			}
			if len(resp.Choices) == 0 {
				t.Fatal("expected at least one choice")
			}
			if got := resp.Choices[0].Message.Content; got != tc.expectedContent {
				t.Errorf("content mismatch: got %q, want %q", got, tc.expectedContent)
			}
		})
	}
}

func TestParseStreamingChatResponse_ProviderError(t *testing.T) {
	t.Parallel()

	const first = `data: {"error":null,"choices":[{"delta":{"content":"partial"}}]}` + "\n\n"
	const failure = `data: {"error":{"message":"upstream unavailable","type":"server_error","code":502}}` + "\n\n"
	const withChoice = `data: {"error":{"code":502},"choices":[{"delta":{"content":"unexpected"},"finish_reason":"error"}]}`
	const last = `data: {"choices":[{"delta":{"content":"unexpected"}}]}` + "\n\ndata: [DONE]\n\n"

	for _, tc := range []struct {
		name         string
		body         string
		wantStreamed string
		wantError    string
	}{
		{"first event", failure + last, "", "upstream unavailable"},
		{"after content", first + failure + last, "partial", "upstream unavailable"},
		{"error with a choice but no message", first + withChoice, "partial", "API returned an error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(tc.body)),
			}
			var streamed bytes.Buffer
			req := &ChatRequest{
				StreamingFunc: func(_ context.Context, chunk []byte) error {
					_, err := streamed.Write(chunk)
					return err
				},
			}

			resp, err := parseStreamingChatResponse(t.Context(), r, req)
			require.ErrorContains(t, err, tc.wantError)
			require.Nil(t, resp)
			require.Equal(t, tc.wantStreamed, streamed.String())
		})
	}
}

type cancelOnRead struct {
	io.Reader
	cancel context.CancelFunc
}

func (r cancelOnRead) Read(p []byte) (int, error) {
	r.cancel()
	return r.Reader.Read(p)
}

func TestParseStreamingChatResponse_CanceledMidStream(t *testing.T) {
	t.Parallel()

	const first = `data: {"choices":[{"delta":{"content":"partial"}}]}` + "\n\n"
	for _, tc := range []struct {
		name string
		tail io.Reader
	}{
		{"interrupted body", iotest.ErrReader(context.Canceled)},
		{"buffered data", bytes.NewBufferString(`data: {"choices":[{"delta":{"content":"ignored"}}]}` + "\n\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			// Cancel on the next read, after the first event has reached the consumer.
			body := io.MultiReader(bytes.NewBufferString(first), cancelOnRead{tc.tail, cancel})
			r := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}
			var streamed bytes.Buffer
			req := &ChatRequest{StreamingFunc: func(_ context.Context, chunk []byte) error {
				_, err := streamed.Write(chunk)
				return err
			}}

			resp, err := parseStreamingChatResponse(ctx, r, req)
			require.ErrorIs(t, err, context.Canceled)
			require.Nil(t, resp)
			require.Equal(t, "partial", streamed.String())
		})
	}
}
