package dolt

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/schema"
)

type indexFailureDB struct {
	DB
	id  string
	err error
}

func (db *indexFailureDB) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	if strings.HasPrefix(query, "INSERT INTO ") {
		db.id = args[0].(string)
		return nil, nil
	}
	return nil, db.err
}

func TestAddDocumentsIndexFailure(t *testing.T) {
	t.Parallel()
	db := &indexFailureDB{err: errors.New("index build failed")}
	store := Store{
		db:                                    db,
		embedder:                              stubEmbedder{vec: []float32{1, 0, 0}},
		embeddingTableName:                    "embeddings",
		createEmbeddingIndexAfterAddDocuments: true,
	}
	ids, err := store.AddDocuments(t.Context(), []schema.Document{{PageContent: "first"}})
	require.ErrorIs(t, err, db.err)
	require.NotEmpty(t, db.id)
	require.Equal(t, []string{db.id}, ids)
}
