package chains

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms/fake"
	"github.com/tmc/langchaingo/prompts"
	"github.com/tmc/langchaingo/schema"
)

func TestMapRerankDocumentsOutputKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, outer, inner string
		intermediate       bool
	}{
		{"custom outer", "answer", "text", false},
		{"custom inner", "text", "ranked", false},
		{"custom with steps", "answer", "ranked", true},
		{"defaults", "text", "text", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := fake.NewFakeLLM([]string{"first answer\nScore: 10", "winning answer\nScore: 90"})
			inner := NewLLMChain(model, prompts.NewPromptTemplate("{{.context}}", []string{"context"}))
			inner.OutputKey = tc.inner
			chain := NewMapRerankDocuments(inner)
			chain.OutputKey = tc.outer
			chain.ReturnIntermediateSteps = tc.intermediate
			keys := []string{tc.outer}
			if tc.intermediate {
				keys = append(keys, "intermediateSteps")
			}
			assert.Equal(t, keys, chain.GetOutputKeys())
			result, err := Call(context.Background(), chain, map[string]any{
				"input_documents": []schema.Document{{PageContent: "first"}, {PageContent: "second"}},
			})
			require.NoError(t, err)
			assert.Equal(t, "winning answer", result[tc.outer])
			if tc.intermediate {
				assert.Len(t, result["intermediateSteps"], 2)
			}
		})
	}
}
