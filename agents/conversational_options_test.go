package agents_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/prompts"
)

type promptRecordingModel struct {
	lastPrompt string
}

func (m *promptRecordingModel) Call(_ context.Context, prompt string, _ ...llms.CallOption) (string, error) {
	m.lastPrompt = prompt
	return "AI:done", nil
}

func (m *promptRecordingModel) GenerateContent(_ context.Context, messages []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	var b strings.Builder
	for _, msg := range messages {
		for _, part := range msg.Parts {
			if tc, ok := part.(llms.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
	}
	m.lastPrompt = b.String()
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "AI:done"}}}, nil
}

func TestConversationalAgentUsesSystemAndExtraMessages(t *testing.T) {
	t.Parallel()
	model := &promptRecordingModel{}
	agent := agents.NewConversationalAgent(
		model,
		nil,
		agents.WithMaxIterations(3),
		agents.NewOpenAIOption().WithSystemMessage("talk like a pirate"),
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.NewHumanMessagePromptTemplate("please talk like a pirate", nil),
		}),
	)
	executor := agents.NewExecutor(agent)
	res, err := chains.Run(context.Background(), executor, "what is the answer for 2 + 2?")
	require.NoError(t, err)
	require.Contains(t, model.lastPrompt, "talk like a pirate")
	require.Contains(t, model.lastPrompt, "please talk like a pirate")
	require.Contains(t, model.lastPrompt, "what is the answer for 2 + 2?")
	require.Equal(t, "done", res)
	require.Equal(t, []string{"input"}, agent.GetInputKeys())
}

func TestConversationalAgentDefaultPromptUnchangedWithoutSystemMessage(t *testing.T) {
	t.Parallel()
	model := &promptRecordingModel{}
	agent := agents.NewConversationalAgent(model, nil)
	_, finish, err := agent.Plan(context.Background(), nil, map[string]string{"input": "hello"})
	require.NoError(t, err)
	require.NotNil(t, finish)
	require.NotContains(t, model.lastPrompt, "system:")
	require.Contains(t, model.lastPrompt, "Assistant is designed to be able to assist")
}
