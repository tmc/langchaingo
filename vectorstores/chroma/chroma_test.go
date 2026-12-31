package chroma

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	chromago "github.com/amikos-tech/chroma-go"
	chromatypes "github.com/amikos-tech/chroma-go/types"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/vectorstores"
)

type queryEmbedding struct {
	chromatypes.EmbeddingFunction
}

func (queryEmbedding) EmbedDocuments(context.Context, []string) ([]*chromatypes.Embedding, error) {
	return []*chromatypes.Embedding{chromatypes.NewEmbeddingFromFloat32([]float32{1})}, nil
}

func TestSimilaritySearchScores(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"ids":[["a","b","c"]],
			"documents":[["exact","near","far"]],
			"metadatas":[[{}, {}, {}]],
			"distances":[[0,0.25,2]]
		}`)
	}))
	defer server.Close()

	client, err := chromago.NewClient(server.URL)
	require.NoError(t, err)
	collection := chromago.NewCollection(client.ApiClient, "id", "test", nil, queryEmbedding{}, "", "")
	store := Store{collection: collection, distanceFunction: DefaultDistanceFunc}

	docs, err := store.SimilaritySearch(t.Context(), "query", 3)
	require.NoError(t, err)
	require.Len(t, docs, 3)
	require.Equal(t, float32(1), docs[0].Score)
	require.Equal(t, float32(0.8), docs[1].Score)
	require.Equal(t, "far", docs[2].PageContent)
	require.Equal(t, float32(1.0/3), docs[2].Score)

	docs, err = store.SimilaritySearch(t.Context(), "query", 3, vectorstores.WithScoreThreshold(0.8))
	require.NoError(t, err)
	require.Len(t, docs, 2)
	require.Equal(t, "near", docs[1].PageContent)

	for _, metric := range []chromatypes.DistanceFunction{chromatypes.COSINE, chromatypes.IP} {
		// An existing collection can have a different metric from the requested default.
		collection.Metadata[chromatypes.HNSWSpace] = string(metric)
		docs, err = store.SimilaritySearch(t.Context(), "query", 3)
		require.NoError(t, err)
		require.Len(t, docs, 2)
		require.Equal(t, float32(0.75), docs[1].Score)
	}
}
