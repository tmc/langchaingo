package mongovector

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"

	"github.com/tmc/langchaingo/embeddings"
)

// mockLLM will create consistent text embeddings mocking the OpenAI
// text-embedding-3-small algorithm.
type mockLLM struct {
	seen map[string][]float32
	dim  int
}

var _ embeddings.EmbedderClient = &mockLLM{}

// createEmbedding will return vector embeddings for the mock LLM, maintaining
// consistency.
func (emb *mockLLM) CreateEmbedding(_ context.Context, texts []string) ([][]float32, error) {
	if emb.seen == nil {
		emb.seen = map[string][]float32{}
	}

	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		if f32s := emb.seen[text]; len(f32s) > 0 {
			vectors[i] = f32s

			continue
		}

		vectors[i] = newNormalizedVector(emb.dim)
		emb.seen[text] = vectors[i] // ensure consistency
	}

	return vectors, nil
}

func newNormalizedFloat32() (float32, error) {
	maxInt := big.NewInt(1 << 24)
	n, err := rand.Int(rand.Reader, maxInt)
	if err != nil {
		return 0.0, fmt.Errorf("failed to normalize float32")
	}
	return 2.0*(float32(n.Int64())/float32(maxInt.Int64())) - 1.0, nil
}

// Create a vector of values between [-1, 1] of the specified size.
func newNormalizedVector(dim int) []float32 {
	vector := make([]float32, dim)
	for i := range vector {
		vector[i], _ = newNormalizedFloat32()
	}

	return vector
}
