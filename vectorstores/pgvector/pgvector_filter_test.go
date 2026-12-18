package pgvector

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/vectorstores"
)

var errQueryCaptured = errors.New("query captured")

type recordingConn struct {
	sql  string
	args []any
}

func (r *recordingConn) Ping(context.Context) error            { return nil }
func (r *recordingConn) Begin(context.Context) (pgx.Tx, error) { return nil, errQueryCaptured }
func (r *recordingConn) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errQueryCaptured
}
func (r *recordingConn) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	r.sql = sql
	r.args = args
	return nil, errQueryCaptured
}
func (r *recordingConn) QueryRow(context.Context, string, ...any) pgx.Row       { return nil }
func (r *recordingConn) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults { return nil }

type stubEmbedder struct {
	vec []float32
}

func (e stubEmbedder) EmbedDocuments(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = e.vec
	}
	return out, nil
}

func (e stubEmbedder) EmbedQuery(_ context.Context, _ string) ([]float32, error) {
	return e.vec, nil
}

func assertPGPlaceholders(t *testing.T, query string, args []any) {
	t.Helper()
	for i := 1; i <= len(args); i++ {
		require.Contains(t, query, fmt.Sprintf("$%d", i))
	}
	require.NotContains(t, query, fmt.Sprintf("$%d", len(args)+1))
}

func TestBuildSimilaritySearchQueryParameterizesFilters(t *testing.T) {
	t.Parallel()

	store := Store{
		embeddingTableName:  "langchain_pg_embedding",
		collectionTableName: "langchain_pg_collection",
		collectionName:      "default",
	}

	maliciousKey := "key' OR '1'='1"
	maliciousVal := "' OR '1'='1; DROP TABLE langchain_pg_embedding; --"
	maliciousNS := "col' OR '1'='1"
	vec := pgvector.NewVector([]float32{0.1, 0.2, 0.3})

	t.Run("no filters", func(t *testing.T) {
		t.Parallel()
		query, args := store.buildSimilaritySearchQuery("default", 0, map[string]any{}, 3, vec, 5)
		assertPGPlaceholders(t, query, args)
		require.Equal(t, []any{3, vec, 5, "default"}, args)
		require.Contains(t, query, "WHERE TRUE")
		require.Contains(t, query, "langchain_pg_collection.name=$4")
	})

	t.Run("malicious filters and namespace with score threshold", func(t *testing.T) {
		t.Parallel()
		filter := map[string]any{
			"zeta":       42,
			maliciousKey: maliciousVal,
			"alpha":      "safe",
		}
		query, args := store.buildSimilaritySearchQuery(maliciousNS, 0.5, filter, 3, vec, 10)
		assertPGPlaceholders(t, query, args)

		require.NotContains(t, query, maliciousKey)
		require.NotContains(t, query, maliciousVal)
		require.NotContains(t, query, maliciousNS)
		require.NotContains(t, query, "DROP TABLE")
		require.NotContains(t, query, "'1'='1")

		require.Contains(t, query, "data.distance < 0.500000")
		require.Contains(t, query, "(data.cmetadata ->> $5::text) = $6 AND (data.cmetadata ->> $7::text) = $8 AND (data.cmetadata ->> $9::text) = $10")
		require.Equal(t, []any{
			3, vec, 10, maliciousNS,
			"alpha", "safe",
			maliciousKey, maliciousVal,
			"zeta", "42",
		}, args)
	})
}

func TestBuildSearchQueryParameterizesFilters(t *testing.T) {
	t.Parallel()

	store := Store{
		embeddingTableName:  "langchain_pg_embedding",
		collectionTableName: "langchain_pg_collection",
		collectionName:      "default",
	}

	maliciousKey := "k') OR 1=1 --"
	maliciousVal := "' OR '1'='1"
	maliciousNS := "ns' UNION SELECT 1,2 --"

	t.Run("no filters", func(t *testing.T) {
		t.Parallel()
		query, args := store.buildSearchQuery("default", map[string]any{}, 5)
		assertPGPlaceholders(t, query, args)
		require.Equal(t, []any{5, "default"}, args)
		require.Contains(t, query, "WHERE langchain_pg_collection.name=$2 AND TRUE")
	})

	t.Run("malicious filters and namespace", func(t *testing.T) {
		t.Parallel()
		filter := map[string]any{
			"b":          true,
			maliciousKey: maliciousVal,
			"a":          "val",
		}
		query, args := store.buildSearchQuery(maliciousNS, filter, 7)
		assertPGPlaceholders(t, query, args)

		require.NotContains(t, query, maliciousKey)
		require.NotContains(t, query, maliciousVal)
		require.NotContains(t, query, maliciousNS)
		require.NotContains(t, query, "UNION SELECT")

		require.Contains(t, query,
			"(langchain_pg_embedding.cmetadata ->> $3::text) = $4 AND (langchain_pg_embedding.cmetadata ->> $5::text) = $6 AND (langchain_pg_embedding.cmetadata ->> $7::text) = $8")
		require.Equal(t, []any{
			7, maliciousNS,
			"a", "val",
			"b", "true",
			maliciousKey, maliciousVal,
		}, args)
	})
}

func TestStoreSearchMethodsBindFilterArgs(t *testing.T) {
	t.Parallel()

	maliciousKey := "area' OR '1'='1"
	maliciousVal := "' OR '1'='1"

	t.Run("SimilaritySearch", func(t *testing.T) {
		t.Parallel()
		conn := &recordingConn{}
		store := Store{
			conn:                conn,
			embedder:            stubEmbedder{vec: []float32{1, 2}},
			embeddingTableName:  "langchain_pg_embedding",
			collectionTableName: "langchain_pg_collection",
			collectionName:      "docs",
		}
		_, err := store.SimilaritySearch(
			context.Background(),
			"hello",
			4,
			vectorstores.WithFilters(map[string]any{maliciousKey: maliciousVal}),
		)
		require.ErrorIs(t, err, errQueryCaptured)
		assertPGPlaceholders(t, conn.sql, conn.args)
		require.False(t, strings.Contains(conn.sql, maliciousKey))
		require.False(t, strings.Contains(conn.sql, maliciousVal))
		require.Equal(t, []any{2, pgvector.NewVector([]float32{1, 2}), 4, "docs", maliciousKey, maliciousVal}, conn.args)
	})

	t.Run("Search", func(t *testing.T) {
		t.Parallel()
		conn := &recordingConn{}
		store := Store{
			conn:                conn,
			embeddingTableName:  "langchain_pg_embedding",
			collectionTableName: "langchain_pg_collection",
			collectionName:      "docs",
		}
		_, err := store.Search(
			context.Background(),
			4,
			vectorstores.WithFilters(map[string]any{maliciousKey: maliciousVal}),
		)
		require.ErrorIs(t, err, errQueryCaptured)
		assertPGPlaceholders(t, conn.sql, conn.args)
		require.False(t, strings.Contains(conn.sql, maliciousKey))
		require.False(t, strings.Contains(conn.sql, maliciousVal))
		require.Equal(t, []any{4, "docs", maliciousKey, maliciousVal}, conn.args)
	})
}
