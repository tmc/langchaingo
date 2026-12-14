package mongovector

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/embeddings"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestNew(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		opts      []Option
		wantIndex string
		wantPath  string
	}{
		{
			name:      "nil options",
			opts:      nil,
			wantIndex: "vector_index",
			wantPath:  "plot_embedding",
		},
		{
			name:      "no options",
			opts:      []Option{},
			wantIndex: "vector_index",
			wantPath:  "plot_embedding",
		},
		{
			name:      "mixed custom options",
			opts:      []Option{WithIndex("custom_vector_index")},
			wantIndex: "custom_vector_index",
			wantPath:  "plot_embedding",
		},
		{
			name: "all custom options",
			opts: []Option{
				WithIndex("custom_vector_index"),
				WithPath("custom_plot_embedding"),
			},
			wantIndex: "custom_vector_index",
			wantPath:  "custom_plot_embedding",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			embedder, err := embeddings.NewEmbedder(&mockLLM{})
			require.NoError(t, err, "failed to construct embedder")

			store := New(&mongo.Collection{}, embedder, test.opts...)

			assert.Equal(t, test.wantIndex, store.index)
			assert.Equal(t, test.wantPath, store.path)
		})
	}
}
