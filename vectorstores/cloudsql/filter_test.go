package cloudsql

import (
	"testing"

	"github.com/tmc/langchaingo/vectorstores"
)

func TestSimilaritySearchRejectsInvalidFilters(t *testing.T) {
	t.Parallel()
	// A rejected filter must not reach the nil embedder or database.
	store := VectorStore{metadataColumns: []string{"area"}}
	for _, filter := range []any{
		[]string{"area"},
		map[string]any{"area": nil},
		map[string]any{"kind": "city"}, // No JSON column.
	} {
		_, err := store.SimilaritySearch(t.Context(), "query", 0, vectorstores.WithFilters(filter))
		if err == nil {
			t.Errorf("SimilaritySearch with filter %#v succeeded", filter)
		}
	}
}
