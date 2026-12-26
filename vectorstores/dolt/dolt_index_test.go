package dolt_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/embeddings"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/vectorstores/dolt"
)

func TestEmbeddingIndex(t *testing.T) {
	db, err := sql.Open("mysql", doltConnectionString(t))
	require.NoError(t, err)
	defer db.Close()

	embedder, err := embeddings.NewEmbedder(embeddings.EmbedderClientFunc(
		func(_ context.Context, texts []string) ([][]float32, error) {
			vectors := make([][]float32, len(texts))
			for i := range texts {
				vectors[i] = []float32{1, 0, 0}
			}
			return vectors, nil
		}))
	require.NoError(t, err)

	for _, deferred := range []bool{false, true} {
		t.Run(fmt.Sprintf("deferred=%t", deferred), func(t *testing.T) {
			ctx := t.Context()
			suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
			table := "emb_" + suffix
			collection := "col_" + suffix
			opts := []dolt.Option{
				dolt.WithDB(db),
				dolt.WithEmbedder(embedder),
				dolt.WithEmbeddingTableName(table),
				dolt.WithCollectionTableName(collection),
				dolt.WithCreateEmbeddingIndexAfterAddDocuments(deferred),
			}
			store, err := dolt.New(ctx, opts...)
			require.NoError(t, err)
			defer func() { require.NoError(t, store.DropTables(ctx)) }()

			checkSchema := func(nullable string, indexed bool) {
				t.Helper()
				var got, name, ddl string
				row := db.QueryRowContext(ctx, `SELECT is_nullable FROM information_schema.columns
WHERE table_schema = DATABASE() AND table_name = ? AND column_name = 'embedding'`, table)
				require.NoError(t, row.Scan(&got))
				require.Equal(t, nullable, got)
				require.NoError(t, db.QueryRowContext(ctx, "SHOW CREATE TABLE "+table).Scan(&name, &ddl))
				require.Equal(t, indexed, strings.Contains(ddl, "VECTOR KEY"), ddl)
			}
			checkSchema("NO", !deferred)
			_, err = store.AddDocuments(ctx, []schema.Document{{PageContent: "first"}})
			require.NoError(t, err)
			checkSchema("NO", true)

			// Prior to Dolt 1.82.3 an indexed embedding column could be nullable.
			_, err = db.ExecContext(ctx, "ALTER TABLE "+table+" MODIFY COLUMN embedding JSON NULL")
			require.NoError(t, err)
			checkSchema("YES", true)
			reopened, err := dolt.New(ctx, opts...)
			require.NoError(t, err)
			_, err = reopened.AddDocuments(ctx, []schema.Document{{PageContent: "second"}})
			require.NoError(t, err)
			docs, err := reopened.SimilaritySearch(ctx, "query", 2)
			require.NoError(t, err)
			require.Len(t, docs, 2)
			require.ElementsMatch(t, []string{"first", "second"}, []string{docs[0].PageContent, docs[1].PageContent})
			checkSchema("YES", true)

			// A failed deferred index build could leave rows but no vector index.
			_, err = db.ExecContext(ctx, "DROP INDEX "+table+"_embedding_idx ON "+table)
			require.NoError(t, err)
			checkSchema("YES", false)
			for range 2 {
				_, err := dolt.New(ctx, append(opts, dolt.WithPreDeleteDatabase(true))...)
				require.ErrorContains(t, err, "NOT NULL")
				require.Zero(t, db.Stats().InUse)
			}
			var rows int
			require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&rows))
			require.Equal(t, 2, rows)
			checkSchema("YES", false)
		})
	}
}
