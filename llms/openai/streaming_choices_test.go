package openai

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms"
)

func streamChoices(t *testing.T, n int, stream string, callback llms.CallOption) (*llms.ContentResponse, error) {
	t.Helper()
	model, err := New(WithToken("test-key"), WithHTTPClient(functionCallStream(stream)))
	require.NoError(t, err)
	messages := []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "Hello")}
	return model.GenerateContent(t.Context(), messages, llms.WithN(n), callback)
}

func TestStreamingMultipleChoices(t *testing.T) {
	t.Parallel()

	const stream = `data: {"choices":[{"index":1,"delta":{"reasoning_content":"second"}},{"index":0,"delta":{"reasoning_content":"first"}}]}

data: {"choices":[{"index":0,"delta":{"content":"Hel"}}]}

data: {"choices":[{"index":1,"delta":{"content":"Bye"},"finish_reason":"length"}]}

data: {"choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}]}

data: [DONE]

`
	var text, reasoning strings.Builder
	resp, err := streamChoices(t, 2, stream,
		llms.WithStreamingReasoningFunc(func(_ context.Context, thought, chunk []byte) error {
			reasoning.Write(thought)
			text.Write(chunk)
			return nil
		}))
	require.NoError(t, err)

	assert.Equal(t, "Hello", text.String())
	assert.Equal(t, "first", reasoning.String())
	require.Len(t, resp.Choices, 2)
	assert.Equal(t, "Hello", resp.Choices[0].Content)
	assert.Equal(t, "first", resp.Choices[0].ReasoningContent)
	assert.Equal(t, "stop", resp.Choices[0].StopReason)
	assert.Equal(t, "Bye", resp.Choices[1].Content)
	assert.Equal(t, "second", resp.Choices[1].ReasoningContent)
	assert.Equal(t, "length", resp.Choices[1].StopReason)
}

func TestStreamingToolCallsByChoice(t *testing.T) {
	t.Parallel()

	// Both choices use tool index zero. Their argument fragments arrive interleaved.
	const stream = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"weather","arguments":"{\"city\":"}}]}}]}

data: {"choices":[{"index":1,"delta":{"tool_calls":[{"index":0,"id":"call_b","type":"function","function":{"name":"weather","arguments":"{\"city\":"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]},"finish_reason":"tool_calls"}]}

data: {"choices":[{"index":1,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Tokyo\"}"}}]},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"prompt_tokens":6,"completion_tokens":10,"total_tokens":16}}

data: [DONE]

`
	var chunks strings.Builder
	resp, err := streamChoices(t, 2, stream,
		llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
			chunks.Write(chunk)
			return nil
		}))
	require.NoError(t, err)

	assert.Contains(t, chunks.String(), "call_a")
	assert.Contains(t, chunks.String(), "Paris")
	assert.NotContains(t, chunks.String(), "call_b")
	assert.NotContains(t, chunks.String(), "Tokyo")
	require.Len(t, resp.Choices, 2)
	want := []llms.ToolCall{
		{ID: "call_a", Type: "function", FunctionCall: &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Paris"}`}},
		{ID: "call_b", Type: "function", FunctionCall: &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Tokyo"}`}},
	}
	for i, choice := range resp.Choices {
		assert.Equal(t, []llms.ToolCall{want[i]}, choice.ToolCalls)
		assert.Equal(t, "tool_calls", choice.StopReason)
		assert.Equal(t, 16, choice.GenerationInfo["TotalTokens"])
	}
	assert.Equal(t, []llms.ContentPart{want[0]}, resp.AssistantMessage().Parts)
}

func TestStreamingFunctionCallInSecondChoice(t *testing.T) {
	t.Parallel()

	const stream = `data: {"choices":[{"index":0,"delta":{"content":"A"}},{"index":1,"delta":{"function_call":{"name":"lookup","arguments":"{"}}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"},{"index":1,"delta":{"function_call":{"arguments":"}"}},"finish_reason":"function_call"}]}

data: [DONE]

`
	resp, err := streamChoices(t, 2, stream, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 2)
	assert.Equal(t, "A", resp.Choices[0].Content)
	assert.Nil(t, resp.Choices[0].FuncCall)
	assert.Equal(t, &llms.FunctionCall{Name: "lookup", Arguments: "{}"}, resp.Choices[1].FuncCall)
}

func TestStreamingMixedCallsByChoice(t *testing.T) {
	t.Parallel()

	// Both choices finish with function_call, but only the first uses legacy deltas.
	const stream = `data: {"choices":[{"index":1,"delta":{"tool_calls":[{"id":"call_b","type":"function","function":{"name":"weather","arguments":"{\"n\":"}}]}},{"index":0,"delta":{"function_call":{"name":"get_","arguments":"{"}}}]}

data: {"choices":[{"index":0,"delta":{"function_call":{"name":"time","arguments":"}"}},"finish_reason":"function_call"},{"index":1,"delta":{"tool_calls":[{"function":{"arguments":"1}"}}]},"finish_reason":"function_call"}]}

data: [DONE]

`
	var chunks []string
	resp, err := streamChoices(t, 2, stream, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
		chunks = append(chunks, string(chunk))
		return nil
	}))
	require.NoError(t, err)
	assert.Equal(t, []string{`{"name":"get_","arguments":"{"}`, `{"name":"time","arguments":"}"}`}, chunks)
	require.Len(t, resp.Choices, 2)
	assert.Equal(t, &llms.FunctionCall{Name: "get_time", Arguments: "{}"}, resp.Choices[0].FuncCall)
	assert.Empty(t, resp.Choices[0].ToolCalls)
	require.Len(t, resp.Choices[1].ToolCalls, 1)
	assert.Equal(t, "function_call", resp.Choices[1].StopReason)
	assert.Equal(t, &llms.FunctionCall{Name: "weather", Arguments: `{"n":1}`}, resp.Choices[1].FuncCall)
	assert.Equal(t, resp.Choices[1].ToolCalls[0].FunctionCall, resp.Choices[1].FuncCall)
}

func TestStreamingMissingFunctionCallInSecondChoice(t *testing.T) {
	t.Parallel()

	const stream = `data: {"choices":[{"index":0,"delta":{"content":"A"},"finish_reason":"stop"},{"index":1,"delta":{},"finish_reason":"function_call"}]}

data: [DONE]

`
	var text strings.Builder
	resp, err := streamChoices(t, 2, stream, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
		text.Write(chunk)
		return nil
	}))
	require.EqualError(t, err, "openai: choice 1 finished with function_call but returned no function call")
	assert.Equal(t, "A", text.String())
	assert.Nil(t, resp)
}

func TestStreamingIncompleteChoices(t *testing.T) {
	t.Parallel()

	const first = `{"index":0,"delta":{"content":"A"},"finish_reason":"stop"},`
	for _, tt := range []struct {
		name     string
		choices  string
		wantText string
		wantErr  string
	}{
		{"missing first choice", `{"index":1,"delta":{"content":"alternative"}}`, "", "choice 0"},
		{"null tool call", first + `{"index":1,"delta":{"tool_calls":[null]},"finish_reason":"tool_calls"}`, "A", "choice 1"},
		{"missing index", first + `{"delta":{"content":"B"},"finish_reason":"length"}`, "A", "choice index"},
		{"null index", first + `{"index":null,"delta":{"content":"B"},"finish_reason":"length"}`, "A", "choice index"},
		{"unindexed separate event", `{"delta":{"content":"B"}}`, "", "choice index"},
		{"fractional index", `{"index":0.5,"delta":{"content":"B"}}`, "", "choice index"},
		{"index underflows to zero", first + `{"index":1e-400,"delta":{"content":"B"}}`, "A", "invalid choice index 1e-400"},
		{"index rounds to one", first + `{"index":1.0,"delta":{"content":"B"}},` +
			`{"index":1.0000000000000001,"delta":{"content":"C"}}`, "A", "invalid choice index 1.0000000000000001"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stream := `data: {"choices":[` + tt.choices + "]}\n\ndata: [DONE]\n\n"
			var text strings.Builder
			resp, err := streamChoices(t, 2, stream, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
				text.Write(chunk)
				return nil
			}))
			assert.Equal(t, tt.wantText, text.String())
			require.ErrorContains(t, err, tt.wantErr)
			var protocolErr *llms.Error
			require.ErrorAs(t, err, &protocolErr)
			assert.Equal(t, "openai", protocolErr.Provider)
			assert.Equal(t, llms.ErrCodeUnknown, protocolErr.Code)
			assert.Nil(t, resp)
		})
	}
}

func TestStreamingSingleChoiceIndex(t *testing.T) {
	t.Parallel()

	const stream = `data: {"choices":[{"delta":{"content":"A"}}]}

data: {"choices":[{"index":null,"delta":{"content":"B"}}]}

data: {"choices":[{"index":0.0,"delta":{"content":"C"},"finish_reason":"stop"}]}

data: [DONE]

`
	var text strings.Builder
	resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
		text.Write(chunk)
		return nil
	}))
	require.NoError(t, err)
	assert.Equal(t, "ABC", text.String())
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "ABC", resp.Choices[0].Content)
	assert.Equal(t, "stop", resp.Choices[0].StopReason)
}

func TestStreamingChoiceCallbackErrors(t *testing.T) {
	t.Parallel()

	const stream = `data: {"choices":[{"index":0,"delta":{"content":"A"}}]}` + "\n\ndata: [DONE]\n\n"
	for _, callback := range []llms.CallOption{
		llms.WithStreamingFunc(func(context.Context, []byte) error { return io.ErrClosedPipe }),
		llms.WithStreamingReasoningFunc(func(context.Context, []byte, []byte) error { return io.ErrClosedPipe }),
	} {
		resp, err := streamChoices(t, 2, stream, callback)
		assert.Nil(t, resp)
		require.ErrorIs(t, err, io.ErrClosedPipe)
		var protocolErr *llms.Error
		assert.NotErrorAs(t, err, &protocolErr)
	}
}

func TestStreamingChoicesProviderError(t *testing.T) {
	t.Parallel()

	const stream = `data: {"choices":[{"index":1,"delta":{"content":"alternate"}},{"index":0,"delta":{"content":"partial"}}]}

data: {"error":{"message":"provider unavailable"},"choices":[{"index":0,"delta":{"content":"ignored"}}]}

data: [DONE]

`
	var text strings.Builder
	resp, err := streamChoices(t, 2, stream, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
		text.Write(chunk)
		return nil
	}))
	require.ErrorContains(t, err, "provider unavailable")
	assert.Nil(t, resp)
	assert.Equal(t, "partial", text.String())
}
