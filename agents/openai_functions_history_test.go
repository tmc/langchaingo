package agents_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/memory"
	"github.com/tmc/langchaingo/prompts"
	"github.com/tmc/langchaingo/testing/llmtest"
	"github.com/tmc/langchaingo/tools"
)

func TestOpenAIFunctionsAgentMessageHistory(t *testing.T) {
	t.Parallel()
	model := &llmtest.MockLLM{}
	agent := agents.NewOpenAIFunctionsAgent(model, nil,
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.MessagesPlaceholder{VariableName: "history"},
		}),
	)
	executor := agents.NewExecutor(agent, agents.WithMemory(
		memory.NewConversationBuffer(memory.WithReturnMessages(true)),
	))

	first, err := chains.Run(t.Context(), executor, "Remember my name is Sam.")
	require.NoError(t, err)
	system := llms.TextParts(llms.ChatMessageTypeSystem, "You are a helpful AI assistant.")
	name := llms.TextParts(llms.ChatMessageTypeHuman, "Remember my name is Sam.")
	require.Equal(t, []llms.MessageContent{system, name}, model.LastMessages)

	_, err = chains.Run(t.Context(), executor, "What is my name?")
	require.NoError(t, err)
	require.Equal(t, []llms.MessageContent{
		system, name,
		llms.TextParts(llms.ChatMessageTypeAI, first),
		llms.TextParts(llms.ChatMessageTypeHuman, "What is my name?"),
	}, model.LastMessages)
}

func TestOpenAIFunctionsAgentToolHistory(t *testing.T) {
	t.Parallel()
	model := &llmtest.MockLLM{}
	agent := agents.NewOpenAIFunctionsAgent(model, nil,
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			&prompts.MessagesPlaceholder{VariableName: "conversation"},
		}),
	)
	call := llms.ToolCall{
		ID: "previous", Type: "function",
		FunctionCall: &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Rome"}`},
	}
	wind := llms.ToolCall{
		ID: "wind", Type: "function",
		FunctionCall: &llms.FunctionCall{Name: "wind", Arguments: `{"city":"Rome"}`},
	}
	// A persisted response can contain a copy of the first tool call in both fields.
	first := *call.FunctionCall
	history := memory.NewChatMessageHistory(memory.WithPreviousMessages([]llms.ChatMessage{
		llms.HumanChatMessage{Content: "Weather in Rome?"},
		&llms.AIChatMessage{Content: "Checking.", FunctionCall: &first, ToolCalls: []llms.ToolCall{call, wind}},
		&llms.ToolChatMessage{ID: "previous", Content: "12 C"},
		llms.ToolChatMessage{ID: "wind", Content: "calm"},
		llms.AIChatMessage{Content: "12 degrees."},
	}))
	executor := agents.NewExecutor(agent, agents.WithMemory(memory.NewConversationBuffer(
		memory.WithMemoryKey("conversation"), memory.WithReturnMessages(true), memory.WithChatHistory(history),
	)))

	_, err := chains.Run(t.Context(), executor, "And Paris?")
	require.NoError(t, err)
	require.Equal(t, []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, "You are a helpful AI assistant."),
		llms.TextParts(llms.ChatMessageTypeHuman, "Weather in Rome?"),
		{Role: llms.ChatMessageTypeAI, Parts: []llms.ContentPart{llms.TextPart("Checking."), call, wind}},
		{Role: llms.ChatMessageTypeTool, Parts: []llms.ContentPart{llms.ToolCallResponse{ToolCallID: "previous", Content: "12 C"}}},
		{Role: llms.ChatMessageTypeTool, Parts: []llms.ContentPart{llms.ToolCallResponse{ToolCallID: "wind", Content: "calm"}}},
		llms.TextParts(llms.ChatMessageTypeAI, "12 degrees."),
		llms.TextParts(llms.ChatMessageTypeHuman, "And Paris?"),
	}, model.LastMessages)
}

func TestOpenAIFunctionsAgentNestedHistory(t *testing.T) {
	t.Parallel()
	model := &llmtest.MockLLM{}
	inner := prompts.NewChatPromptTemplate([]prompts.MessageFormatter{
		prompts.NewSystemMessagePromptTemplate("Past conversation", nil),
		&prompts.MessagesPlaceholder{VariableName: "history"},
	})
	outer := prompts.NewChatPromptTemplate([]prompts.MessageFormatter{&inner})
	agent := agents.NewOpenAIFunctionsAgent(model, nil,
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{outer}),
	)
	executor := agents.NewExecutor(agent)
	for _, name := range []string{"Kim", "Alex"} {
		_, err := chains.Call(t.Context(), executor, map[string]any{
			"input":   "What is my name?",
			"history": []llms.ChatMessage{llms.HumanChatMessage{Content: name}},
		})
		require.NoError(t, err)
		require.Equal(t, []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeSystem, "You are a helpful AI assistant."),
			llms.TextParts(llms.ChatMessageTypeSystem, "Past conversation"),
			llms.TextParts(llms.ChatMessageTypeHuman, name),
			llms.TextParts(llms.ChatMessageTypeHuman, "What is my name?"),
		}, model.LastMessages)
	}
}

func TestOpenAIFunctionsAgentRejectsNilHistoryTemplate(t *testing.T) {
	t.Parallel()
	for _, invalid := range []prompts.MessageFormatter{
		(*prompts.ChatPromptTemplate)(nil), (*prompts.MessagesPlaceholder)(nil),
	} {
		model := &llmtest.MockLLM{}
		agent := agents.NewOpenAIFunctionsAgent(model, nil,
			agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
				prompts.NewChatPromptTemplate([]prompts.MessageFormatter{invalid}),
			}),
		)
		executor := agents.NewExecutor(agent, agents.WithMemory(
			memory.NewConversationBuffer(memory.WithReturnMessages(true)),
		))
		_, err := chains.Run(t.Context(), executor, "hello")
		require.ErrorIs(t, err, agents.ErrExecutorInputNotString)
		require.Zero(t, model.GenerateCount)
	}
}

func TestExecutorRejectsInvalidMessageInputs(t *testing.T) {
	t.Parallel()
	model := &llmtest.MockLLM{}
	agent := agents.NewOpenAIFunctionsAgent(model, nil,
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.MessagesPlaceholder{VariableName: "history"},
		}),
	)
	reserved := agents.NewOpenAIFunctionsAgent(model, nil,
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.MessagesPlaceholder{VariableName: "input"},
		}),
	)
	textOnly := agents.NewOpenAIFunctionsAgent(model, nil,
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.NewHumanMessagePromptTemplate("{{.history}}", []string{"history"}),
		}),
	)
	nestedText := prompts.NewChatPromptTemplate([]prompts.MessageFormatter{
		prompts.NewHumanMessagePromptTemplate("{{.history}}", []string{"history"}),
	})
	mixed := agents.NewOpenAIFunctionsAgent(model, nil,
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.MessagesPlaceholder{VariableName: "history"}, &nestedText,
		}),
	)
	messages := []llms.ChatMessage{llms.HumanChatMessage{Content: "hello"}}
	fn := &llms.FunctionCall{Name: "weather", Arguments: `{"city":"Rome"}`}
	invalid := llms.AIChatMessage{ToolCalls: []llms.ToolCall{
		{ID: "first", Type: "function", FunctionCall: fn},
		{ID: "second", Type: "function"},
	}}
	missing := &llms.AIChatMessage{Content: "Checking.", ToolCalls: []llms.ToolCall{{ID: "first", Type: "function"}}}
	legacy := llms.AIChatMessage{FunctionCall: fn}
	conflicting := llms.AIChatMessage{
		FunctionCall: &llms.FunctionCall{Name: fn.Name, Arguments: `{"city":"Paris"}`},
		ToolCalls:    []llms.ToolCall{{ID: "first", Type: "function", FunctionCall: fn}},
	}
	response := llms.FunctionChatMessage{Name: "weather", Content: "12 C"}
	for _, tc := range []struct {
		name  string
		agent agents.Agent
		key   string
		value any
	}{
		{"current input", reserved, "input", messages},
		{"scratchpad", agent, "agent_scratchpad", messages},
		{"undeclared key", agent, "unknown", messages},
		{"wrong list type", agent, "history", []string{"hello"}},
		{"text placeholder", textOnly, "history", messages},
		{"mixed placeholder", mixed, "history", messages},
		{"missing message", agent, "history", []llms.ChatMessage{nil}},
		{"nil message pointer", agent, "history", []llms.ChatMessage{(*llms.AIChatMessage)(nil)}},
		{"incomplete tool call", agent, "history", []llms.ChatMessage{invalid}},
		{"incomplete tool call pointer", agent, "history", []llms.ChatMessage{missing}},
		{"conflicting function call", agent, "history", []llms.ChatMessage{conflicting}},
		{"legacy function call", agent, "history", []llms.ChatMessage{legacy}},
		{"legacy function call pointer", agent, "history", []llms.ChatMessage{&legacy}},
		{"legacy function result", agent, "history", []llms.ChatMessage{response}},
		{"legacy function result pointer", agent, "history", []llms.ChatMessage{&response}},
		{"text agent", agents.NewConversationalAgent(model, nil), "history", messages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputs := map[string]any{"input": "again?", "history": ""}
			inputs[tc.key] = tc.value
			_, err := chains.Call(t.Context(), agents.NewExecutor(tc.agent), inputs)
			require.ErrorIs(t, err, agents.ErrExecutorInputNotString)
			require.ErrorContains(t, err, tc.key)
		})
	}
	require.Zero(t, model.GenerateCount)
}

// historyCalculator uses the previous answer as the operand on the first
// iteration and reports both the operand and the tool result on the second.
type historyCalculator struct{ llmtest.MockLLM }

func (*historyCalculator) GenerateContent(
	_ context.Context, messages []llms.MessageContent, options ...llms.CallOption,
) (*llms.ContentResponse, error) {
	var opts llms.CallOptions
	for _, opt := range options {
		opt(&opts)
	}
	if opts.MaxTokens != 32 {
		return nil, fmt.Errorf("got max tokens %d, want 32", opts.MaxTokens)
	}
	if len(messages) != 3 && len(messages) != 5 {
		return nil, fmt.Errorf("got %d messages, want 3 or 5", len(messages))
	}
	previous, ok := messages[1].Parts[0].(llms.TextContent)
	if !ok {
		return nil, fmt.Errorf("unexpected history: %v", messages[1])
	}
	choice := &llms.ContentChoice{}
	if len(messages) == 3 {
		choice.ToolCalls = []llms.ToolCall{{
			ID: "add", Type: "function",
			FunctionCall: &llms.FunctionCall{Name: "calculator", Arguments: `{"__arg1":"` + previous.Text + `+1"}`},
		}}
	} else {
		if len(messages[3].Parts) != 1 {
			return nil, fmt.Errorf("unexpected tool call parts: %v", messages[3].Parts)
		}
		response, ok := messages[4].Parts[0].(llms.ToolCallResponse)
		if !ok || response.ToolCallID != "add" {
			return nil, fmt.Errorf("unexpected tool result: %v", messages[4])
		}
		choice.Content = previous.Text + " + 1 = " + response.Content
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{choice}}, nil
}

func TestOpenAIFunctionsAgentConcurrentHistory(t *testing.T) {
	t.Parallel()
	agent := agents.NewOpenAIFunctionsAgent(&historyCalculator{}, []tools.Tool{tools.Calculator{}},
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.MessagesPlaceholder{VariableName: "history"},
		}),
	)
	executor := agents.NewExecutor(agent, agents.WithMaxIterations(2))
	for _, number := range []int{3, 11} {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			t.Parallel()
			inputs := map[string]any{
				"history": []llms.ChatMessage{llms.AIChatMessage{Content: fmt.Sprint(number)}},
				"input":   "Add one.",
			}
			result, err := chains.Call(t.Context(), executor, inputs, chains.WithMaxTokens(32))
			require.NoError(t, err)
			require.Equal(t, fmt.Sprintf("%d + 1 = %d", number, number+1), result["output"])
		})
	}
}
