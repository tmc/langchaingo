package openai

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms"
)

func TestStreamingInterleavedToolCalls(t *testing.T) {
	t.Parallel()

	// Two calls to the same function start together. The next fragment belongs to the first call.
	const stream = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"first","type":"function","function":{"name":"weather","arguments":"{\"city\":"}},{"index":1,"id":"second","type":"function","function":{"name":"weather","arguments":"{\"city\":"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"\"Tokyo\"}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	want := []llms.ToolCall{
		{ID: "first", Type: "function", FunctionCall: &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Paris"}`}},
		{ID: "second", Type: "function", FunctionCall: &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Tokyo"}`}},
	}
	assert.Equal(t, want, resp.Choices[0].ToolCalls)
	assert.Equal(t, want[0].FunctionCall, resp.Choices[0].FuncCall)
	assert.Equal(t, []llms.ContentPart{want[0], want[1]}, resp.AssistantMessage().Parts)
}

func TestStreamingToolCallIndicesByChoice(t *testing.T) {
	t.Parallel()

	// The second choice reuses index zero, and the first choice starts with a sparse index.
	const stream = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1000000000,"id":"last","type":"function","function":{"name":"get_"}}]}},{"index":1,"delta":{"tool_calls":[{"index":0,"id":"other","type":"function","function":{"name":"time","arguments":"{"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0.0,"id":"first","type":"function","function":{"name":"date"}},{"index":1000000000,"function":{"name":"city"}}]}}]}

data: {"choices":[{"index":1,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"},{"index":0,"delta":{"tool_calls":[{"index":1000000000,"type":"function","function":{"arguments":"{}"}},{"index":0,"function":{"arguments":"{}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	var chunks []string
	resp, err := streamChoices(t, 2, stream, llms.WithStreamingReasoningFunc(func(_ context.Context, _, chunk []byte) error {
		chunks = append(chunks, string(chunk))
		return nil
	}))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 2)
	assert.Equal(t, []llms.ToolCall{
		{ID: "first", Type: "function", FunctionCall: &llms.FunctionCall{Name: "date", Arguments: "{}"}},
		{ID: "last", Type: "function", FunctionCall: &llms.FunctionCall{Name: "get_city", Arguments: "{}"}},
	}, resp.Choices[0].ToolCalls)
	assert.Equal(t, []llms.ToolCall{
		{ID: "other", Type: "function", FunctionCall: &llms.FunctionCall{Name: "time", Arguments: "{}"}},
	}, resp.Choices[1].ToolCalls)
	assert.Equal(t, []string{
		`[{"id":"last","type":"function","function":{"name":"get_","arguments":""}}]`,
		`[{"id":"first","type":"function","function":{"name":"date","arguments":""}},{"type":"","function":{"name":"city","arguments":""}}]`,
		`[{"type":"function","function":{"name":"","arguments":"{}"}},{"type":"","function":{"name":"","arguments":"{}"}}]`,
	}, chunks)
}

func TestStreamingInvalidToolCallIndex(t *testing.T) {
	t.Parallel()

	const first = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"first","type":"function","function":{"name":"weather"}}]}}]}`
	for _, tt := range []struct {
		name  string
		delta string
		want  string
	}{
		{"negative", `{"index":-1}`, "invalid tool call index"},
		{"fraction", `{"index":1.0000000000000001}`, "invalid tool call index"},
		{"overflow", `{"index":18446744073709551616}`, "invalid tool call index"},
		{"non-numeric", `{"index":"bad"}`, "invalid tool call index"},
		{"conflicting IDs", `{"index":0,"id":"second","type":"function","function":{"name":"time"}}`, "conflicting tool call IDs"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stream := first + "\n\n" + `data: {"choices":[{"delta":{"tool_calls":[` + tt.delta + `]}}]}` + "\n\ndata: [DONE]\n\n"
			var chunks []string
			resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
				chunks = append(chunks, string(chunk))
				return nil
			}))
			require.ErrorContains(t, err, tt.want)
			var protocolErr *llms.Error
			require.ErrorAs(t, err, &protocolErr)
			assert.Equal(t, "openai", protocolErr.Provider)
			assert.Nil(t, resp)
			assert.Len(t, chunks, 1)
		})
	}
}

func TestStreamingUnindexedToolCalls(t *testing.T) {
	t.Parallel()

	const stream = `data: {"choices":[{"delta":{"tool_calls":[{"id":"a","type":"function","function":{"name":"lookup","arguments":"{\"n\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":null,"function":{"arguments":"1}"}},{"id":"b","type":"function","function":{"name":"lookup","arguments":"{\"n\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"2}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, []llms.ToolCall{
		{ID: "a", Type: "function", FunctionCall: &llms.FunctionCall{Name: "lookup", Arguments: `{"n":1}`}},
		{ID: "b", Type: "function", FunctionCall: &llms.FunctionCall{Name: "lookup", Arguments: `{"n":2}`}},
	}, resp.Choices[0].ToolCalls)
}

func TestStreamingMixedToolCallIndices(t *testing.T) {
	t.Parallel()

	// Only the indexed calls should trade places. The first call doesn't own index zero.
	const stream = `data: {"choices":[{"delta":{"tool_calls":[{"id":"a","type":"function","function":{"name":"first","arguments":"{}"}},{"index":8,"id":"d","type":"function","function":{"name":"last","arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"id":"c","type":"function","function":{"name":"third","arguments":"{}"}},{"index":0,"id":"b","type":"function","function":{"name":"second","arguments":"{}"}}]}}]}

data: [DONE]

`
	resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	choice := resp.Choices[0]
	require.Len(t, choice.ToolCalls, 4)
	for i, id := range []string{"a", "b", "c", "d"} {
		assert.Equal(t, id, choice.ToolCalls[i].ID)
	}
	assert.Equal(t, &llms.FunctionCall{Name: "first", Arguments: "{}"}, choice.FuncCall)
}

func TestStreamingToolCallLateIndex(t *testing.T) {
	t.Parallel()

	// The ID identifies an earlier unindexed call. Its complete name repeats after arguments start.
	const stream = `data: {"choices":[{"delta":{"tool_calls":[{"id":"late","type":"function","function":{"name":"lookup","arguments":"{"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"other","type":"function","function":{"name":"go"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":3,"id":"late","function":{"name":"lookup","arguments":"\"n\":1"}},{"index":1,"function":{"name":"go","arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":3,"function":{"name":"lookup","arguments":"}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, []llms.ToolCall{
		{ID: "other", Type: "function", FunctionCall: &llms.FunctionCall{Name: "gogo", Arguments: "{}"}},
		{ID: "late", Type: "function", FunctionCall: &llms.FunctionCall{Name: "lookup", Arguments: `{"n":1}`}},
	}, resp.Choices[0].ToolCalls)
}

func TestStreamingToolCallContinuations(t *testing.T) {
	t.Parallel()

	// Only a lacks an index. Its next fragment supplies one, then just its ID.
	const stream = `data: {"choices":[{"delta":{"tool_calls":[{"index":null,"id":"a","type":"function","function":{"name":"city","arguments":"{"}},{"index":8,"id":"b","type":"function","function":{"name":"lookup","arguments":""}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":2,"function":{"arguments":"\"n\":1"}},{"index":8,"id":"b","function":{"name":"lookup","arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, []llms.ToolCall{
		{ID: "a", Type: "function", FunctionCall: &llms.FunctionCall{Name: "city", Arguments: `{"n":1}`}},
		{ID: "b", Type: "function", FunctionCall: &llms.FunctionCall{Name: "lookup", Arguments: "{}"}},
	}, resp.Choices[0].ToolCalls)
}

func TestStreamingAmbiguousToolCallIndex(t *testing.T) {
	t.Parallel()

	// Neither earlier call can be singled out. Keep the new index separate until its ID arrives.
	const stream = `data: {"choices":[{"delta":{"tool_calls":[{"id":"a","type":"function","function":{"name":"first","arguments":"{}"}},{"id":"b","type":"function","function":{"name":"second","arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"third"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	resp, err := streamChoices(t, 1, stream, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	require.Len(t, resp.Choices[0].ToolCalls, 3)
	for i, id := range []string{"a", "b", "c"} {
		assert.Equal(t, id, resp.Choices[0].ToolCalls[i].ID)
		assert.Equal(t, "{}", resp.Choices[0].ToolCalls[i].FunctionCall.Arguments)
	}
}
