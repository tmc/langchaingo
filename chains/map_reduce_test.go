package chains

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/memory"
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

// TestMapReduceReduceErrorWithIntermediateSteps ensures that a failing reduce
// chain surfaces its error instead of panicking when ReturnIntermediateSteps is
// set: the reduce chain returns a nil map on error, and adding the intermediate
// steps to it must not write to a nil map.
func TestMapReduceReduceErrorWithIntermediateSteps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	reduceErr := errors.New("reduce failed")
	reduceChain := &mockChain{
		inputKeys:  []string{"input_documents"},
		outputKeys: []string{"text"},
		memory:     memory.NewSimple(),
	}

	reduceChain.On("Call", mock.Anything, mock.Anything, mock.Anything).Return(nil, reduceErr)

	c := NewMapReduceDocuments(
		NewLLMChain(
			&testLanguageModel{},
			prompts.NewPromptTemplate("{{.context}}", []string{"context"}),
		),
		reduceChain,
	)

	c.ReturnIntermediateSteps = true

	result, err := c.Call(ctx, map[string]any{
		"input_documents": []schema.Document{{PageContent: "foo"}},
	})

	require.ErrorIs(t, err, reduceErr)
	require.Nil(t, result)
}
