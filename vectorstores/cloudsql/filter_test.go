package cloudsql

import (
	"slices"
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

func TestSearchWhereLimit(t *testing.T) {
	t.Parallel()
	store := VectorStore{
		metadataColumns:    []string{"area"},
		metadataJSONColumn: defaultMetadataJSONColumn,
		k:                  defaultK,
	}
	WithK(2)(&store)

	for _, tt := range []struct {
		name         string
		numDocuments int
		opts         []vectorstores.Option
		wantWhere    string
		wantArgs     []any
	}{
		{"zero fallback", 0, nil, "", []any{2}},
		{"negative fallback", -1, nil, "", []any{2}},
		{"below k", 1, nil, "", []any{1}},
		{"equal k", 2, nil, "", []any{2}},
		{"above k", 5, nil, "", []any{5}},
		{
			"filtered override",
			3,
			[]vectorstores.Option{vectorstores.WithFilters(map[string]any{"area": 1800})},
			`WHERE "area" = $2`,
			[]any{3, 1800},
		},
		{
			"filtered negative fallback",
			-2,
			[]vectorstores.Option{vectorstores.WithFilters(map[string]any{"area": 1800})},
			`WHERE "area" = $2`,
			[]any{2, 1800},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			where, args, err := store.searchWhere(tt.numDocuments, tt.opts...)
			if err != nil {
				t.Fatalf("searchWhere(%d) error = %v", tt.numDocuments, err)
			}
			if where != tt.wantWhere {
				t.Errorf("where = %q, want %q", where, tt.wantWhere)
			}
			if !slices.Equal(args, tt.wantArgs) {
				t.Errorf("args = %#v, want %#v", args, tt.wantArgs)
			}
		})
	}
}
