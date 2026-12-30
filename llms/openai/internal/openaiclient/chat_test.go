package openaiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseStreamingChatResponse_FinishReason(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	mockBody := `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"hello"},"finish_reason":"stop"}]}`
	r := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(mockBody)),
	}

	req := &ChatRequest{
		StreamingFunc: func(_ context.Context, _ []byte) error {
			return nil
		},
	}

	resp, err := parseStreamingChatResponse(ctx, r, req)

	require.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Equal(t, FinishReason("stop"), resp.Choices[0].FinishReason)
}

func TestParseStreamingChatResponse_ReasoningContent(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	mockBody := `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"final answer","reasoning_content":"step-by-step reasoning"},"finish_reason":"stop"}]}`
	r := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(mockBody)),
	}

	req := &ChatRequest{
		StreamingFunc: func(_ context.Context, _ []byte) error {
			return nil
		},
	}

	resp, err := parseStreamingChatResponse(ctx, r, req)

	require.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Equal(t, "final answer", resp.Choices[0].Message.Content)
	assert.Equal(t, "step-by-step reasoning", resp.Choices[0].Message.ReasoningContent)
	assert.Equal(t, FinishReason("stop"), resp.Choices[0].FinishReason)
}

func TestParseStreamingChatResponse_ReasoningFunc(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	mockBody := `
data: {"id":"fa7e4fc5-a05d-4e7b-9a66-a2dd89e91a4e","object":"chat.completion.chunk","created":1738492867,"model":"deepseek-reasoner","system_fingerprint":"fp_7e73fd9a08","choices":[{"index":0,"delta":{"content":null,"reasoning_content":"Okay"},"logprobs":null,"finish_reason":null}]}
`
	r := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(mockBody)),
	}

	req := &ChatRequest{
		StreamingReasoningFunc: func(_ context.Context, reasoningChunk, chunk []byte) error {
			t.Logf("reasoningChunk: %s", string(reasoningChunk))
			t.Logf("chunk: %s", string(chunk))
			return nil
		},
	}

	resp, err := parseStreamingChatResponse(ctx, r, req)

	require.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Equal(t, "", resp.Choices[0].Message.Content)
	assert.Equal(t, "Okay", resp.Choices[0].Message.ReasoningContent)
	assert.Equal(t, FinishReason(""), resp.Choices[0].FinishReason)
}

func TestChatMessage_MarshalUnmarshal(t *testing.T) {
	t.Parallel()
	msg := ChatMessage{
		Role:    "assistant",
		Content: "hello",
		FunctionCall: &FunctionCall{
			Name:      "test",
			Arguments: "func",
		},
	}
	text, err := json.Marshal(msg)
	require.NoError(t, err)
	require.Equal(t, `{"role":"assistant","content":"hello","function_call":{"name":"test","arguments":"func"}}`, string(text)) // nolint: lll

	var msg2 ChatMessage
	err = json.Unmarshal(text, &msg2)
	require.NoError(t, err)
	require.Equal(t, msg, msg2)
}

func TestChatRequest_FunctionCallBehavior_Marshal(t *testing.T) {
	t.Parallel()

	t.Run("string none", func(t *testing.T) {
		req := ChatRequest{
			Model:                "gpt-3.5-turbo",
			FunctionCallBehavior: FunctionCallBehaviorNone,
		}
		b, err := json.Marshal(req)
		require.NoError(t, err)
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(b, &m))
		assert.Equal(t, `"none"`, string(m["function_call"]))
	})

	t.Run("string auto", func(t *testing.T) {
		req := ChatRequest{
			Model:                "gpt-3.5-turbo",
			FunctionCallBehavior: FunctionCallBehaviorAuto,
		}
		b, err := json.Marshal(req)
		require.NoError(t, err)
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(b, &m))
		assert.Equal(t, `"auto"`, string(m["function_call"]))
	})

	t.Run("object form forces specific function", func(t *testing.T) {
		req := ChatRequest{
			Model: "gpt-3.5-turbo",
			FunctionCallBehavior: struct {
				Name string `json:"name"`
			}{Name: "my_function"},
		}
		b, err := json.Marshal(req)
		require.NoError(t, err)
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(b, &m))
		assert.Equal(t, `{"name":"my_function"}`, string(m["function_call"]))
	})

	t.Run("unset is omitted", func(t *testing.T) {
		req := ChatRequest{Model: "gpt-3.5-turbo"}
		b, err := json.Marshal(req)
		require.NoError(t, err)
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(b, &m))
		_, present := m["function_call"]
		assert.False(t, present, "function_call should be omitted when unset")
	})
}

func TestChatMessage_MarshalUnmarshal_WithReasoning(t *testing.T) {
	t.Parallel()
	msg := ChatMessage{
		Role:             "assistant",
		Content:          "final answer",
		ReasoningContent: "step-by-step reasoning",
	}
	text, err := json.Marshal(msg)
	require.NoError(t, err)
	require.Equal(t, `{"role":"assistant","content":"final answer","reasoning_content":"step-by-step reasoning"}`, string(text))

	var msg2 ChatMessage
	err = json.Unmarshal(text, &msg2)
	require.NoError(t, err)
	require.Equal(t, msg, msg2)
}

func TestParseStreamingChatResponse_FunctionCall(t *testing.T) {
	t.Parallel()
	mockBody := "" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"function_call\":{\"name\":\"get_\",\"arguments\":\"\"}}}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"{\\\"city\\\":\"}}}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"function_call\":{\"arguments\":\"\\\"Boston\\\"}\"}}} ]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
		"data: [DONE]\n\n"
	r := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(mockBody)),
	}

	var chunks []string
	req := &ChatRequest{
		StreamingFunc: func(_ context.Context, chunk []byte) error {
			chunks = append(chunks, string(chunk))
			return nil
		},
	}

	resp, err := parseStreamingChatResponse(t.Context(), r, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, FinishReasonFunctionCall, resp.Choices[0].FinishReason)
	require.NotNil(t, resp.Choices[0].Message.FunctionCall)
	assert.Equal(t, &FunctionCall{
		Name:      "get_weather",
		Arguments: `{"city":"Boston"}`,
	}, resp.Choices[0].Message.FunctionCall)
	assert.Equal(t, []string{
		`{"name":"get_","arguments":""}`,
		`{"name":"weather","arguments":"{\"city\":"}`,
		`{"name":"","arguments":"\"Boston\"}"}`,
		"",
	}, chunks)
}

func BenchmarkParseStreamingChatResponse_FunctionCall(b *testing.B) {
	const mockBody = "" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"function_call\":{\"name\":\"get_\",\"arguments\":\"\"}}}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"{\\\"city\\\":\"}}}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"function_call\":{\"arguments\":\"\\\"Boston\\\"}\"}}} ]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
		"data: [DONE]\n\n"

	req := &ChatRequest{
		StreamingFunc: func(_ context.Context, _ []byte) error {
			return nil
		},
	}
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		r := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(bytes.NewBufferString(mockBody)),
		}
		resp, err := parseStreamingChatResponse(ctx, r, req)
		if err != nil {
			b.Fatal(err)
		}
		if resp.Choices[0].Message.FunctionCall == nil {
			b.Fatal("expected assembled FunctionCall")
		}
	}
}

func TestCompletedStreamCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var chunk StreamedChatResponsePayload
	require.NoError(t, json.Unmarshal([]byte(`{"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}]}`), &chunk))
	ch := make(chan StreamedChatResponsePayload, 1)
	ch <- chunk
	close(ch)

	// The reader has finished before the last callback cancels the context.
	req := &ChatRequest{StreamingFunc: func(context.Context, []byte) error {
		cancel()
		return nil
	}}
	resp, err := combineStreamingChatResponse(ctx, req, ch)
	require.NoError(t, err)
	require.Equal(t, "answer", resp.Choices[0].Message.Content)
}
