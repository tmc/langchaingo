package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/llms"
)

type recordingCallbackHandler struct {
	callbacks.SimpleHandler
	events  []string
	endResp *llms.ContentResponse
}

func (h *recordingCallbackHandler) HandleLLMGenerateContentStart(_ context.Context, _ []llms.MessageContent) {
	h.events = append(h.events, "start")
}

func (h *recordingCallbackHandler) HandleLLMGenerateContentEnd(_ context.Context, res *llms.ContentResponse) {
	h.events = append(h.events, "end")
	h.endResp = res
}

func newSSEServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newJSONServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

type streamedFunctionCallCase struct {
	name           string
	sseBody        string
	wantContent    string
	wantStopReason string
	wantFuncCall   *llms.FunctionCall
	wantToolCalls  []llms.ToolCall
	wantChunks     []string
	wantTokens     int
}

func runStreamedFunctionCallCases(t *testing.T, cases []streamedFunctionCallCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newSSEServer(t, tc.sseBody)
			cb := &recordingCallbackHandler{}
			model, err := New(WithToken("test"), WithBaseURL(srv.URL), WithCallback(cb))
			require.NoError(t, err)

			var gotChunks []string
			resp, err := model.GenerateContent(t.Context(), []llms.MessageContent{
				llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Boston?"),
			}, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
				cb.events = append(cb.events, "chunk:"+string(chunk))
				gotChunks = append(gotChunks, string(chunk))
				return nil
			}))
			require.NoError(t, err)
			require.Len(t, resp.Choices, 1)

			c := resp.Choices[0]
			assert.Equal(t, tc.wantContent, c.Content)
			assert.Equal(t, tc.wantStopReason, c.StopReason)
			assert.Equal(t, tc.wantFuncCall, c.FuncCall)
			assert.Equal(t, tc.wantToolCalls, c.ToolCalls)
			assert.Equal(t, tc.wantChunks, gotChunks)
			if tc.wantTokens > 0 {
				assert.Equal(t, tc.wantTokens, c.GenerationInfo["TotalTokens"])
			}

			// Verify callback lifecycle ordering: start -> all chunks -> end.
			require.GreaterOrEqual(t, len(cb.events), 2)
			assert.Equal(t, "start", cb.events[0])
			assert.Equal(t, "end", cb.events[len(cb.events)-1])
			assert.Equal(t, resp, cb.endResp)
		})
	}
}

func TestStreamedFunctionCall_Assembly(t *testing.T) {
	t.Parallel()
	runStreamedFunctionCallCases(t, []streamedFunctionCallCase{
		{
			name: "chunked_name_and_arguments_with_usage",
			sseBody: "" +
				"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"function_call\":{\"name\":\"get_\",\"arguments\":\"\"}}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"{\\\"city\\\":\"}}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"function_call\":{\"arguments\":\"\\\"Boston\\\"}\"}}} ]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":20,\"total_tokens\":30}}\n\n" +
				"data: [DONE]\n\n",
			wantStopReason: "function_call",
			wantFuncCall:   &llms.FunctionCall{Name: "get_weather", Arguments: `{"city":"Boston"}`},
			wantChunks: []string{
				`{"name":"get_","arguments":""}`,
				`{"name":"weather","arguments":"{\"city\":"}`,
				`{"name":"","arguments":"\"Boston\"}"}`,
				"",
			},
			wantTokens: 30,
		},
		{
			name: "content_then_legacy_function_call",
			sseBody: "" +
				"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"Checking \"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"Boston...\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"{\\\"city\\\":\\\"Boston\\\"}\"}}} ]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
				"data: [DONE]\n\n",
			wantContent:    "Checking Boston...",
			wantStopReason: "function_call",
			wantFuncCall:   &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Boston"}`},
			wantChunks: []string{
				"Checking ",
				"Boston...",
				`{"name":"weather","arguments":"{\"city\":\"Boston\"}"}`,
				"",
			},
		},
	})
}

func TestStreamedFunctionCall_ToolCallsPrecedence(t *testing.T) {
	t.Parallel()
	runStreamedFunctionCallCases(t, []streamedFunctionCallCase{
		{
			name: "modern_tool_calls_streaming",
			sseBody: "" +
				"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"get_weather\",\"arguments\":\"\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"{\\\"city\\\":\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"\\\"Boston\\\"}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: [DONE]\n\n",
			wantStopReason: "tool_calls",
			wantFuncCall:   &llms.FunctionCall{Name: "get_weather", Arguments: `{"city":"Boston"}`},
			wantToolCalls: []llms.ToolCall{
				{
					ID:           "call_1",
					Type:         "function",
					FunctionCall: &llms.FunctionCall{Name: "get_weather", Arguments: `{"city":"Boston"}`},
				},
			},
			wantChunks: []string{
				`[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]`,
				`[{"type":"","function":{"name":"","arguments":"{\"city\":"}}]`,
				`[{"type":"","function":{"name":"","arguments":"\"Boston\"}"}}]`,
				"",
			},
		},
		{
			name: "modern_tool_calls_take_precedence_over_legacy_function_call",
			sseBody: "" +
				"data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"legacy_fn\",\"arguments\":\"{}\"}}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"call_2\",\"type\":\"function\",\"function\":{\"name\":\"modern_fn\",\"arguments\":\"{\\\"k\\\":1}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
				"data: [DONE]\n\n",
			wantStopReason: "function_call",
			wantFuncCall:   &llms.FunctionCall{Name: "modern_fn", Arguments: `{"k":1}`},
			wantToolCalls: []llms.ToolCall{
				{
					ID:           "call_2",
					Type:         "function",
					FunctionCall: &llms.FunctionCall{Name: "modern_fn", Arguments: `{"k":1}`},
				},
			},
			wantChunks: []string{
				`{"name":"legacy_fn","arguments":"{}"}`,
				`[{"id":"call_2","type":"function","function":{"name":"modern_fn","arguments":"{\"k\":1}"}}]`,
				"",
			},
		},
		{
			name: "modern_tool_calls_with_function_call_finish_reason_without_legacy_payload",
			sseBody: "" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"call_3\",\"type\":\"function\",\"function\":{\"name\":\"modern_only\",\"arguments\":\"{}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
				"data: [DONE]\n\n",
			wantStopReason: "function_call",
			wantFuncCall:   &llms.FunctionCall{Name: "modern_only", Arguments: `{}`},
			wantToolCalls: []llms.ToolCall{
				{
					ID:           "call_3",
					Type:         "function",
					FunctionCall: &llms.FunctionCall{Name: "modern_only", Arguments: `{}`},
				},
			},
			wantChunks: []string{
				`[{"id":"call_3","type":"function","function":{"name":"modern_only","arguments":"{}"}}]`,
				"",
			},
		},
	})
}

func TestStreamedFunctionCall_ReasoningCallback(t *testing.T) {
	t.Parallel()
	sseBody := "" +
		"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Need weather\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"\"}}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"function_call\":{\"arguments\":\"{\\\"city\\\":\\\"Boston\\\"}\"}}} ]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
		"data: [DONE]\n\n"
	srv := newSSEServer(t, sseBody)
	model, err := New(WithToken("test"), WithBaseURL(srv.URL))
	require.NoError(t, err)

	var reasoningChunks, contentChunks []string
	resp, err := model.GenerateContent(t.Context(), []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Boston?"),
	}, llms.WithStreamingReasoningFunc(func(_ context.Context, reasoning, chunk []byte) error {
		reasoningChunks = append(reasoningChunks, string(reasoning))
		contentChunks = append(contentChunks, string(chunk))
		return nil
	}))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "Need weather", resp.Choices[0].ReasoningContent)
	assert.Equal(t, "function_call", resp.Choices[0].StopReason)
	assert.Equal(t, &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Boston"}`}, resp.Choices[0].FuncCall)
	assert.Equal(t, []string{"Need weather", "", "", ""}, reasoningChunks)
	assert.Equal(t, []string{
		"",
		`{"name":"weather","arguments":""}`,
		`{"name":"","arguments":"{\"city\":\"Boston\"}"}`,
		"",
	}, contentChunks)
}

func TestFunctionCallMissingPayload_NonStreamingAndStreaming(t *testing.T) {
	t.Parallel()

	t.Run("streaming_missing_payload", func(t *testing.T) {
		t.Parallel()
		srv := newSSEServer(t, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\ndata: [DONE]\n\n")
		cb := &recordingCallbackHandler{}
		model, err := New(WithToken("test"), WithBaseURL(srv.URL), WithCallback(cb))
		require.NoError(t, err)

		resp, err := model.GenerateContent(t.Context(), []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Boston?"),
		}, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
		require.ErrorContains(t, err, "function_call")
		assert.Nil(t, resp)
		assert.Equal(t, []string{"start"}, cb.events)
	})

	t.Run("non_streaming_missing_payload", func(t *testing.T) {
		t.Parallel()
		srv := newJSONServer(t, `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"function_call"}]}`)
		cb := &recordingCallbackHandler{}
		model, err := New(WithToken("test"), WithBaseURL(srv.URL), WithCallback(cb))
		require.NoError(t, err)

		resp, err := model.GenerateContent(t.Context(), []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Boston?"),
		})
		require.ErrorContains(t, err, "function_call")
		assert.Nil(t, resp)
		assert.Equal(t, []string{"start"}, cb.events)
	})
}

func TestStreamedFunctionCall_CallbackErrorPropagation(t *testing.T) {
	t.Parallel()
	sseBody := "" +
		"data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"\"}}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"function_call\":{\"arguments\":\"{\\\"city\\\":\"}}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"function_call\"}]}\n\n" +
		"data: [DONE]\n\n"
	srv := newSSEServer(t, sseBody)
	cb := &recordingCallbackHandler{}
	model, err := New(WithToken("test"), WithBaseURL(srv.URL), WithCallback(cb))
	require.NoError(t, err)

	sentinel := errors.New("stop streaming")
	calls := 0
	resp, err := model.GenerateContent(t.Context(), []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Boston?"),
	}, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
		calls++
		if calls == 2 {
			return sentinel
		}
		var delta llms.FunctionCall
		return json.Unmarshal(chunk, &delta)
	}))
	require.ErrorIs(t, err, sentinel)
	assert.Nil(t, resp)
	assert.Equal(t, 2, calls)
	assert.Equal(t, []string{"start"}, cb.events)
}

func TestStreamedFunctionCall_ContextCancellation(t *testing.T) {
	t.Parallel()

	t.Run("callback_returns_ctx_err", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, ok := w.(http.Flusher)
			require.True(t, ok)
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"\"}}}]}\n\n")
			flusher.Flush()
			<-r.Context().Done()
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		model, err := New(WithToken("test"), WithBaseURL(srv.URL))
		require.NoError(t, err)

		resp, err := model.GenerateContent(ctx, []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Boston?"),
		}, llms.WithStreamingFunc(func(cbCtx context.Context, _ []byte) error {
			cancel()
			return cbCtx.Err()
		}))
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, resp)
	})

	t.Run("cancelled_between_chunks_callback_returns_nil", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, ok := w.(http.Flusher)
			require.True(t, ok)
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"weather\",\"arguments\":\"\"}}}]}\n\n")
			flusher.Flush()
			<-r.Context().Done()
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		model, err := New(WithToken("test"), WithBaseURL(srv.URL))
		require.NoError(t, err)

		resp, err := model.GenerateContent(ctx, []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Boston?"),
		}, llms.WithStreamingFunc(func(_ context.Context, _ []byte) error {
			cancel()
			return nil
		}))
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, resp)
	})
}
