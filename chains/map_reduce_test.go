package chains

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms/fake"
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

func TestMapReduceDocumentsReduceError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		intermediate bool
		fail         bool
	}{
		{name: "steps=false/error=false", intermediate: false, fail: false},
		{name: "steps=false/error=true", intermediate: false, fail: true},
		{name: "steps=true/error=false", intermediate: true, fail: false},
		{name: "steps=true/error=true", intermediate: true, fail: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mapChain := NewLLMChain(
				fake.NewFakeLLM([]string{"mapped document"}),
				prompts.NewPromptTemplate("{{.context}}", []string{"context"}),
			)
			responses := []string{"combined answer"}
			if tc.fail {
				responses = nil
			}
			reduce := NewStuffDocuments(NewLLMChain(
				fake.NewFakeLLM(responses),
				prompts.NewPromptTemplate("{{.context}}", []string{"context"}),
			))
			chain := NewMapReduceDocuments(mapChain, reduce)
			chain.ReturnIntermediateSteps = tc.intermediate
			chain.MaxNumberOfConcurrent = 1

			var result map[string]any
			var err error
			require.NotPanics(t, func() {
				result, err = Call(context.Background(), chain, map[string]any{
					"input_documents": []schema.Document{{PageContent: "document"}},
				})
			})
			if tc.fail {
				require.ErrorContains(t, err, "no responses configured")
				require.Nil(t, result)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "combined answer", result["text"])
			if tc.intermediate {
				assert.Equal(t, []map[string]any{{"text": "mapped document"}}, result[_intermediateStepsOutputKey])
			} else {
				_, ok := result[_intermediateStepsOutputKey]
				assert.False(t, ok)
			}
		})
	}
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
	reduceChain.AssertExpectations(t)
}
