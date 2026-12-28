package chains

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/memory"
	"github.com/tmc/langchaingo/prompts"
)

func TestConversationalRetrievalQACombineHistory(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name           string
		returnMessages bool
	}{
		{"string", false},
		{"messages", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			answer := &testLanguageModel{expResult: "34"}
			prompt := prompts.NewPromptTemplate(
				"{{.chat_history}}|{{.question}}|{{.context}}",
				[]string{"chat_history", "question", "context"},
			)
			chain := NewConversationalRetrievalQA(
				NewStuffDocuments(NewLLMChain(answer, prompt)),
				LoadCondenseQuestionGenerator(&testLanguageModel{expResult: "What is bar?"}),
				testRetriever{},
				memory.NewConversationBuffer(memory.WithReturnMessages(tt.returnMessages)),
			)

			_, err := Run(t.Context(), chain, "What is foo?")
			require.NoError(t, err)
			require.Equal(t, "|What is foo?|foo is 34\n\nbar is 1", answer.recordedPrompt[0].String())

			_, err = Run(t.Context(), chain, "And bar?")
			require.NoError(t, err)
			require.Equal(t, "Human: What is foo?\nAI: 34|What is bar?|foo is 34\n\nbar is 1", answer.recordedPrompt[0].String())
		})
	}
}

func TestConversationalRetrievalQAOmitUndeclaredHistory(t *testing.T) {
	t.Parallel()

	combine := &mockChain{
		inputKeys:  []string{"question", "input_documents"},
		outputKeys: []string{"text"},
		memory:     memory.NewSimple(),
	}
	docs, err := (testRetriever{}).GetRelevantDocuments(t.Context(), "What is bar?")
	require.NoError(t, err)
	combine.On("Call", mock.Anything, map[string]any{
		"question":        "What is bar?",
		"input_documents": docs,
	}, mock.Anything).Return(map[string]any{"text": "1"}, nil).Once()

	chain := NewConversationalRetrievalQA(
		combine,
		LoadCondenseQuestionGenerator(&testLanguageModel{expResult: "What is bar?"}),
		testRetriever{},
		memory.NewConversationBuffer(),
	)
	_, err = chain.Call(t.Context(), map[string]any{"question": "And bar?", "history": "Human: What is foo?"})
	require.NoError(t, err)
	combine.AssertExpectations(t)
}
