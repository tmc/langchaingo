package chains

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/prompts"
	"github.com/tmc/langchaingo/schema"
)

func TestMapReduceInputVariables(t *testing.T) {
	t.Parallel()

	c := MapReduceDocuments{
		LLMChain: NewLLMChain(
			&testLanguageModel{},
			prompts.NewPromptTemplate("{{.text}} {{.foo}}", []string{"text", "foo"}),
		),
		ReduceChain: NewLLMChain(
			&testLanguageModel{},
			prompts.NewPromptTemplate("{{.texts}} {{.baz}}", []string{"texts", "baz"}),
		),
		ReduceDocumentVariableName: "texts",
		LLMChainInputVariableName:  "text",
		InputKey:                   "input",
	}

	inputKeys := c.GetInputKeys()
	expectedLength := 3
	require.Len(t, inputKeys, expectedLength)
}

func TestMapReduce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	c := NewMapReduceDocuments(
		NewLLMChain(
			&testLanguageModel{},
			prompts.NewPromptTemplate("{{.context}}", []string{"context"}),
		),
		NewStuffDocuments(
			NewLLMChain(
				&testLanguageModel{},
				prompts.NewPromptTemplate("{{.context}}", []string{"context"}),
			),
		),
	)

	result, err := Run(ctx, c, []schema.Document{
		{PageContent: "foo"},
		{PageContent: "boo"},
		{PageContent: "zoo"},
		{PageContent: "doo"},
	})
	require.NoError(t, err)
	require.Equal(t, "foo\n\nboo\n\nzoo\n\ndoo", result)
}

func TestMapReduceAutomaticInputVariables(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, mapKey, reduceKey string }{
		{"custom map input", "document", "input_documents"},
		{"custom reduce input", "context", "documents"},
		{"custom map and reduce inputs", "document", "documents"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reduce := NewStuffDocuments(NewLLMChain(&testLanguageModel{}, prompts.NewPromptTemplate("{{.context}}", []string{"context"})))
			reduce.InputKey = tc.reduceKey
			c := NewMapReduceDocuments(
				NewLLMChain(&testLanguageModel{}, prompts.NewPromptTemplate("{{."+tc.mapKey+"}}", []string{tc.mapKey})), reduce,
			)
			result, err := Run(context.Background(), c, []schema.Document{{PageContent: "first"}, {PageContent: "second"}})
			require.NoError(t, err)
			require.Equal(t, "first\n\nsecond", result)
			require.ElementsMatch(t, []string{"input_documents"}, c.GetInputKeys())
		})
	}
}
