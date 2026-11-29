package chains

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms/fake"
	"github.com/tmc/langchaingo/prompts"
	"github.com/tmc/langchaingo/schema"
)

func TestMapReduceDocumentsReduceError(t *testing.T) {
	t.Parallel()
	for _, intermediate := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("steps=%t/error=%t", intermediate, fail), func(t *testing.T) {
				mapChain := NewLLMChain(fake.NewFakeLLM([]string{"mapped document"}),
					prompts.NewPromptTemplate("{{.context}}", []string{"context"}))
				responses := []string{"combined answer"}
				if fail {
					responses = nil
				}
				reduce := NewStuffDocuments(NewLLMChain(fake.NewFakeLLM(responses),
					prompts.NewPromptTemplate("{{.context}}", []string{"context"})))
				chain := NewMapReduceDocuments(mapChain, reduce)
				chain.ReturnIntermediateSteps = intermediate
				chain.MaxNumberOfConcurrent = 1
				var result map[string]any
				var err error
				require.NotPanics(t, func() {
					result, err = Call(context.Background(), chain, map[string]any{
						"input_documents": []schema.Document{{PageContent: "document"}},
					})
				})
				if fail {
					require.ErrorContains(t, err, "no responses configured")
					return
				}
				require.NoError(t, err)
				assert.Equal(t, "combined answer", result["text"])
				if intermediate {
					assert.Len(t, result["intermediateSteps"], 1)
				}
			})
		}
	}
}
