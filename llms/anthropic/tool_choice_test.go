package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms"
)

// captureMessagesBody runs GenerateContent against a stub server and returns
// the decoded JSON request body sent to the Messages API.
func captureMessagesBody(t *testing.T, opts ...llms.CallOption) (map[string]any, error) {
	t.Helper()

	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/messages") {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(messagesResponseJSON))
	}))
	t.Cleanup(server.Close)

	llm, err := New(
		WithToken("test-token"),
		WithModel("claude-haiku-4-5"),
		WithBaseURL(server.URL),
		WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)

	msgs := []llms.MessageContent{
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: "hi"}}},
	}
	_, err = llm.GenerateContent(context.Background(), msgs, opts...)
	return body, err
}

func testTools() []llms.Tool {
	return []llms.Tool{{
		Type: "function",
		Function: &llms.FunctionDefinition{
			Name:       "f",
			Parameters: map[string]any{"type": "object"},
		},
	}}
}

func TestGenerateContentToolChoiceAndTopK(t *testing.T) {
	t.Run("named tool and top_k", func(t *testing.T) {
		body, err := captureMessagesBody(t,
			llms.WithTools(testTools()),
			llms.WithToolChoice(llms.ToolChoice{Type: "function", Function: &llms.FunctionReference{Name: "f"}}),
			llms.WithTopK(5),
		)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"type": "tool", "name": "f"}, body["tool_choice"])
		assert.EqualValues(t, 5, body["top_k"])
	})

	for _, tc := range []struct{ in, want string }{
		{"auto", "auto"},
		{"none", "none"},
		{"any", "any"},
		{"required", "any"},
	} {
		t.Run("string "+tc.in, func(t *testing.T) {
			body, err := captureMessagesBody(t, llms.WithTools(testTools()), llms.WithToolChoice(tc.in))
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"type": tc.want}, body["tool_choice"])
		})
	}

	t.Run("omitted without tools", func(t *testing.T) {
		body, err := captureMessagesBody(t, llms.WithToolChoice("auto"))
		require.NoError(t, err)
		assert.NotContains(t, body, "tool_choice")
		assert.NotContains(t, body, "top_k")
	})

	t.Run("unsupported string errors", func(t *testing.T) {
		_, err := captureMessagesBody(t, llms.WithTools(testTools()), llms.WithToolChoice("bogus"))
		require.Error(t, err)
	})
}
