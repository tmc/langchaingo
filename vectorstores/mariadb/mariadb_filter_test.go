package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/vectorstores"
)

var errQueryCaptured = errors.New("query captured")

type recordingDB struct {
	sql  string
	args []any
}

func (r *recordingDB) PingContext(context.Context) error { return nil }
func (r *recordingDB) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errQueryCaptured
}
func (r *recordingDB) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, errQueryCaptured
}
func (r *recordingDB) QueryContext(_ context.Context, query string, args ...any) (*sql.Rows, error) {
	r.sql = query
	r.args = args
	return nil, errQueryCaptured
}
func (r *recordingDB) QueryRowContext(context.Context, string, ...any) *sql.Row { return nil }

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

func TestBuildSimilaritySearchQueryParameterizesFilters(t *testing.T) {
	t.Parallel()

	store := Store{
		embeddingTableName:  "langchain_mariadb_embedding",
		collectionTableName: "langchain_mariadb_collection",
		databaseName:        "default",
	}

	maliciousKey := "key' OR '1'='1"
	maliciousVal := "' OR '1'='1; DROP TABLE langchain_mariadb_embedding; --"
	maliciousDB := "db' OR '1'='1"
	emb := []byte("[0.1,0.2,0.3]")

	t.Run("no filters", func(t *testing.T) {
		t.Parallel()
		query, args := store.buildSimilaritySearchQuery("default", 0, map[string]any{}, emb, 5)
		require.Equal(t, len(args), strings.Count(query, "?"))
		require.Equal(t, []any{emb, "default", 5}, args)
		require.Contains(t, query, "WHERE TRUE")
		require.Contains(t, query, "t.name = ?")
	})

	t.Run("malicious filters and database name with score threshold", func(t *testing.T) {
		t.Parallel()
		filter := map[string]any{
			"zeta":       42,
			maliciousKey: maliciousVal,
			"alpha":      "safe",
		}
		query, args := store.buildSimilaritySearchQuery(maliciousDB, 0.25, filter, emb, 10)
		require.Equal(t, len(args), strings.Count(query, "?"))

		require.NotContains(t, query, maliciousKey)
		require.NotContains(t, query, maliciousVal)
		require.NotContains(t, query, maliciousDB)
		require.NotContains(t, query, "DROP TABLE")
		require.NotContains(t, query, "'1'='1")

		require.Contains(t, query, "data.distance < 0.750000")
		require.Contains(t, query,
			"JSON_UNQUOTE(JSON_EXTRACT(data.cmetadata, ?)) = ? AND JSON_UNQUOTE(JSON_EXTRACT(data.cmetadata, ?)) = ? AND JSON_UNQUOTE(JSON_EXTRACT(data.cmetadata, ?)) = ?")
		require.Equal(t, []any{
			emb, maliciousDB,
			jsonMemberPath("alpha"), "safe",
			jsonMemberPath(maliciousKey), maliciousVal,
			jsonMemberPath("zeta"), "42",
			10,
		}, args)
	})
}

func TestBuildSearchQueryParameterizesFilters(t *testing.T) {
	t.Parallel()

	store := Store{
		embeddingTableName:  "langchain_mariadb_embedding",
		collectionTableName: "langchain_mariadb_collection",
		databaseName:        "default",
	}

	maliciousKey := "k')) OR 1=1 --"
	maliciousVal := "' OR '1'='1"
	maliciousDB := "db' UNION SELECT 1,2 --"

	t.Run("no filters", func(t *testing.T) {
		t.Parallel()
		query, args := store.buildSearchQuery("default", map[string]any{}, 5)
		require.Equal(t, len(args), strings.Count(query, "?"))
		require.Equal(t, []any{"default", 5}, args)
		require.Contains(t, query, "WHERE langchain_mariadb_collection.name=? AND TRUE")
	})

	t.Run("malicious filters and database name", func(t *testing.T) {
		t.Parallel()
		filter := map[string]any{
			"b":          true,
			maliciousKey: maliciousVal,
			"a":          "val",
		}
		query, args := store.buildSearchQuery(maliciousDB, filter, 7)
		require.Equal(t, len(args), strings.Count(query, "?"))

		require.NotContains(t, query, maliciousKey)
		require.NotContains(t, query, maliciousVal)
		require.NotContains(t, query, maliciousDB)
		require.NotContains(t, query, "UNION SELECT")

		require.Contains(t, query,
			"JSON_UNQUOTE(JSON_EXTRACT(langchain_mariadb_embedding.cmetadata, ?)) = ?")
		require.Equal(t, []any{
			maliciousDB,
			jsonMemberPath("a"), "val",
			jsonMemberPath("b"), "true",
			jsonMemberPath(maliciousKey), maliciousVal,
			7,
		}, args)
	})
}

func TestStoreSearchMethodsBindFilterArgs(t *testing.T) {
	t.Parallel()

	maliciousKey := "area' OR '1'='1"
	maliciousVal := "' OR '1'='1"

	t.Run("SimilaritySearch", func(t *testing.T) {
		t.Parallel()
		db := &recordingDB{}
		store := Store{
			db:                  db,
			embedder:            stubEmbedder{vec: []float32{1, 2}},
			embeddingTableName:  "langchain_mariadb_embedding",
			collectionTableName: "langchain_mariadb_collection",
			databaseName:        "docs",
		}
		_, err := store.SimilaritySearch(
			context.Background(),
			"hello",
			4,
			vectorstores.WithFilters(map[string]any{maliciousKey: maliciousVal}),
		)
		require.ErrorIs(t, err, errQueryCaptured)
		require.Equal(t, len(db.args), strings.Count(db.sql, "?"))
		require.NotContains(t, db.sql, maliciousKey)
		require.NotContains(t, db.sql, maliciousVal)
		require.Equal(t, []any{[]byte("[1,2]"), "docs", jsonMemberPath(maliciousKey), maliciousVal, 4}, db.args)
	})

	t.Run("Search", func(t *testing.T) {
		t.Parallel()
		db := &recordingDB{}
		store := Store{
			db:                  db,
			embeddingTableName:  "langchain_mariadb_embedding",
			collectionTableName: "langchain_mariadb_collection",
			databaseName:        "docs",
		}
		_, err := store.Search(
			context.Background(),
			4,
			vectorstores.WithFilters(map[string]any{maliciousKey: maliciousVal}),
		)
		require.ErrorIs(t, err, errQueryCaptured)
		require.Equal(t, len(db.args), strings.Count(db.sql, "?"))
		require.NotContains(t, db.sql, maliciousKey)
		require.NotContains(t, db.sql, maliciousVal)
		require.Equal(t, []any{"docs", jsonMemberPath(maliciousKey), maliciousVal, 4}, db.args)
	})
}

func TestJSONMemberPathQuoting(t *testing.T) {
	t.Parallel()
	require.Equal(t, `$."alpha"`, jsonMemberPath("alpha"))
	require.Equal(t, `$."*"`, jsonMemberPath("*"))
	require.Equal(t, `$.".secret"`, jsonMemberPath(".secret"))
	require.Equal(t, `$."a\"b c"`, jsonMemberPath(`a"b c`))
}
