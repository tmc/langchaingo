package agents_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/memory"
	"github.com/tmc/langchaingo/testing/llmtest"
)

func TestMRKLConversationHistory(t *testing.T) {
	t.Parallel()

	model := &llmtest.MockLLM{
		GenerateResponse: &llms.ContentResponse{
			Choices: []*llms.ContentChoice{{Content: "Final Answer: Noted."}},
		},
	}
	run := func(executor *agents.Executor, input string) string {
		t.Helper()
		_, err := chains.Run(context.Background(), executor, input)
		require.NoError(t, err)
		require.Len(t, model.LastMessages, 1)
		require.Len(t, model.LastMessages[0].Parts, 1)
		prompt, ok := model.LastMessages[0].Parts[0].(llms.TextContent)
		require.True(t, ok)
		return prompt.Text
	}

	agent := agents.NewOneShotAgent(model, nil)
	first := run(agents.NewExecutor(agent), "I live in Oslo.")
	require.NotContains(t, first, "Previous conversation history")

	mem := agents.WithMemory(memory.NewConversationBuffer())
	executor := agents.NewExecutor(agent, mem)
	require.Equal(t, first, run(executor, "I live in Oslo."))
	second := run(executor, "Where do I live?")
	require.Contains(t, second, "Human: I live in Oslo.\nAI: Noted.")
	require.Contains(t, second, "Question: Where do I live?")

	custom := agents.NewOneShotAgent(model, nil, agents.WithPromptPrefix("Recall: {{.history}}"))
	prompt := run(agents.NewExecutor(custom, mem), "What do you remember?")
	require.Contains(t, prompt, "Recall: Human: I live in Oslo.")
	require.Equal(t, 1, strings.Count(prompt, "I live in Oslo."))
}
