package chains

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/prompts"
	"github.com/tmc/langchaingo/schema"
)

func TestRefineDocumentsExternalInputsInComposition(t *testing.T) {
	c := NewRefineDocuments(
		NewLLMChain(&testLanguageModel{}, prompts.NewPromptTemplate("{{.context}}", []string{"context"})),
		NewLLMChain(&testLanguageModel{}, prompts.NewPromptTemplate("{{.question}}: {{.existing_answer}} + {{.context}}", []string{"question", "existing_answer", "context"})))
	_, err := NewSequentialChain([]Chain{c}, []string{"input_documents"}, []string{"text"})
	require.Error(t, err, "composition must reject missing refine-only question before executing a model")
	require.ElementsMatch(t, []string{"input_documents", "question"}, c.GetInputKeys())
	result, err := Call(context.Background(), c, map[string]any{"input_documents": []schema.Document{{PageContent: "first"}, {PageContent: "second"}}, "question": "why"})
	require.NoError(t, err)
	require.Equal(t, "why: first + second", result["text"])
}
