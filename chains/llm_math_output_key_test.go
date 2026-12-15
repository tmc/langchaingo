package chains

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms/fake"
)

func TestLLMMathInnerOutputKey(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"expression", "text"} {
		t.Run(key, func(t *testing.T) {
			chain := NewLLMMathChain(fake.NewFakeLLM([]string{"```starlark\n6 * 7\n```"}))
			chain.LLMChain.OutputKey = key
			var answer string
			var err error
			require.NotPanics(t, func() { answer, err = Run(context.Background(), chain, "What is six times seven?") })
			require.NoError(t, err)
			require.Equal(t, "42", answer)
		})
	}
}
