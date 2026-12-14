package embeddings

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBatchTexts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		texts     []string
		batchSize int
		expected  [][]string
	}{
		{
			texts:     []string{},
			batchSize: 1,
			expected:  [][]string{},
		},
		{
			texts:     []string{"foo bar zoo"},
			batchSize: 4,
			expected:  [][]string{{"foo bar zoo"}},
		},
		{
			texts:     []string{"foo bar zoo", "foo"},
			batchSize: 7,
			expected:  [][]string{{"foo bar zoo", "foo"}},
		},
		{
			texts:     []string{"foo", "bar", "zoo"},
			batchSize: 2,
			expected:  [][]string{{"foo", "bar"}, {"zoo"}},
		},
		{
			texts:     []string{"foo", "bar", "zoo", "baz", "qux"},
			batchSize: 2,
			expected:  [][]string{{"foo", "bar"}, {"zoo", "baz"}, {"qux"}},
		},
		{
			texts:     []string{"foo", "bar", "zoo", "baz"},
			batchSize: 2,
			expected:  [][]string{{"foo", "bar"}, {"zoo", "baz"}},
		},
		{
			texts:     []string{"foo", "bar", "zoo", "baz", "qux"},
			batchSize: 3,
			expected:  [][]string{{"foo", "bar", "zoo"}, {"baz", "qux"}},
		},
		{
			texts:     []string{"foo", "bar", "zoo", "baz", "qux"},
			batchSize: 6,
			expected:  [][]string{{"foo", "bar", "zoo", "baz", "qux"}},
		},
	}

	for _, tc := range cases {
		assert.Equal(t, tc.expected, BatchTexts(tc.texts, tc.batchSize))
	}
}

func TestBatchedEmbedRetriesTransientErrors(t *testing.T) {
	t.Parallel()

	calls := 0
	client := EmbedderClientFunc(func(ctx context.Context, texts []string) ([][]float32, error) {
		calls++
		if calls < 3 {
			return nil, errors.New("429: Rate limit reached")
		}
		return [][]float32{{0.1, 0.2}}, nil
	})

	emb, err := BatchedEmbed(context.Background(), client, []string{"foo"}, 1)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{0.1, 0.2}}, emb)
	assert.Equal(t, 3, calls)
}

func TestBatchedEmbedStopsRetryOnContextCancel(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	client := EmbedderClientFunc(func(ctx context.Context, texts []string) ([][]float32, error) {
		calls++
		cancel()
		return nil, ctx.Err()
	})

	_, err := BatchedEmbed(ctx, client, []string{"foo"}, 1)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, calls)
}
