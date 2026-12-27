package vectorstores_test

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/embeddings"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/util/alloydbutil"
	"github.com/tmc/langchaingo/util/cloudsqlutil"
	"github.com/tmc/langchaingo/vectorstores"
	"github.com/tmc/langchaingo/vectorstores/alloydb"
	"github.com/tmc/langchaingo/vectorstores/cloudsql"
)

// TestPostgresFilters exercises both adapters with pgvector and fixed embeddings.
// Set PGVECTOR_CONNECTION_STRING to a test database with the vector extension.
func TestPostgresFilters(t *testing.T) {
	dsn := os.Getenv("PGVECTOR_CONNECTION_STRING")
	if dsn == "" {
		t.Skip("set PGVECTOR_CONNECTION_STRING to run the PostgreSQL filter tests")
	}
	for _, provider := range []string{"cloudsql", "alloydb"} {
		for _, tt := range []struct{ name, column string }{
			{"default", "langchain_metadata"},
			{"custom", "props"},
			{"jsonb", "Extra Data"},
			{"dedicated", ""},
			{"exec", "props"},
		} {
			t.Run(provider+"/"+tt.name, func(t *testing.T) {
				cfg, err := pgxpool.ParseConfig(dsn)
				require.NoError(t, err)
				f := &filterTest{column: tt.column}
				cfg.ConnConfig.Tracer = &f.trace
				cfg.MaxConns = 1 // Keep the temporary table on a single connection.
				if tt.name == "exec" {
					// Without a statement description pgx infers JSON types from Go values.
					cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
				}
				pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
				require.NoError(t, err)
				defer pool.Close()

				f.store = filterStore(t, provider, pool, &f.embedder, tt.column)
				if tt.name == "jsonb" {
					_, err = pool.Exec(t.Context(), `ALTER TABLE pg_temp.docs ALTER COLUMN "Extra Data" TYPE jsonb`)
					require.NoError(t, err)
				}
				docs := filterDocs()
				_, err = f.store.AddDocuments(t.Context(), docs)
				require.NoError(t, err)
				require.Equal(t, filterDocs(), docs)

				f.checkFilters(t)
				f.checkInvalid(t)
				if tt.column != "" {
					f.checkJSON(t, pool)
				}
			})
		}
	}
}

// TestPostgresNumDocuments checks that the numDocuments argument, and so a
// retriever's document count, overrides the store's default k.
func TestPostgresNumDocuments(t *testing.T) {
	dsn := os.Getenv("PGVECTOR_CONNECTION_STRING")
	if dsn == "" {
		t.Skip("set PGVECTOR_CONNECTION_STRING to run the PostgreSQL tests")
	}
	for _, provider := range []string{"cloudsql", "alloydb"} {
		t.Run(provider, func(t *testing.T) {
			cfg, err := pgxpool.ParseConfig(dsn)
			require.NoError(t, err)
			var trace queryTrace
			cfg.ConnConfig.Tracer = &trace
			cfg.MaxConns = 1 // Keep the temporary table on a single connection.
			pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
			require.NoError(t, err)
			defer pool.Close()

			// The store is created with k = 2.
			store := filterStore(t, provider, pool, &fixedEmbedder{}, "langchain_metadata")
			_, err = store.AddDocuments(t.Context(), filterDocs())
			require.NoError(t, err)

			tokyo := vectorstores.WithFilters(map[string]any{"City": "Tokyo"})
			checkNumDocuments(t, store, &trace, []numDocCase{
				{"zero fallback", 0, nil, "AB", 2},
				{"negative fallback", -1, nil, "AB", 2},
				{"below k", 1, nil, "A", 1},
				{"equal k", 2, nil, "AB", 2},
				{"above k", 3, nil, "ABC", 3},
				{"filtered below k", 1, []vectorstores.Option{tokyo}, "A", 1},
				{"filtered zero fallback", 0, []vectorstores.Option{tokyo}, "AC", 2},
				{"filtered negative fallback", -1, []vectorstores.Option{tokyo}, "AC", 2},
				{"sql filtered below k", 1, []vectorstores.Option{vectorstores.WithFilters(`"area" > 1500`)}, "B", 1},
			})
			checkRetrieverNumDocuments(t, store, &trace, []numDocCase{
				{"retriever below k", 1, nil, "A", 1},
				{"retriever above k", 3, nil, "ABC", 3},
				{"retriever zero fallback", 0, nil, "AB", 2},
				{"retriever negative fallback", -1, nil, "AB", 2},
				{"retriever filtered below k", 1, []vectorstores.Option{tokyo}, "A", 1},
			})

			// Verify a positive numDocuments overrides a smaller WithK(1) with filters too.
			storeK1 := existingFilterStore(t, provider, pool, &fixedEmbedder{}, 1)
			checkNumDocuments(t, storeK1, &trace, []numDocCase{
				{"k1 filtered zero fallback", 0, []vectorstores.Option{tokyo}, "A", 1},
				{"k1 filtered negative fallback", -1, []vectorstores.Option{tokyo}, "A", 1},
				{"k1 filtered above k", 2, []vectorstores.Option{tokyo}, "AC", 2},
			})
			checkRetrieverNumDocuments(t, storeK1, &trace, []numDocCase{
				{"k1 retriever filtered above k", 2, []vectorstores.Option{tokyo}, "AC", 2},
			})
		})
	}
}

type numDocCase struct {
	name         string
	numDocuments int
	opts         []vectorstores.Option
	want         string
	wantLimit    int
}

func checkNumDocuments(t *testing.T, store vectorstores.VectorStore, trace *queryTrace, cases []numDocCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			docs, err := store.SimilaritySearch(t.Context(), "query", tt.numDocuments, tt.opts...)
			require.NoError(t, err)
			require.Equal(t, tt.want, docContents(docs))
			require.NotEmpty(t, trace.last.Args)
			require.Equal(t, tt.wantLimit, trace.last.Args[0])
		})
	}
}

func checkRetrieverNumDocuments(t *testing.T, store vectorstores.VectorStore, trace *queryTrace, cases []numDocCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			docs, err := vectorstores.ToRetriever(store, tt.numDocuments, tt.opts...).GetRelevantDocuments(t.Context(), "query")
			require.NoError(t, err)
			require.Equal(t, tt.want, docContents(docs))
			require.NotEmpty(t, trace.last.Args)
			require.Equal(t, tt.wantLimit, trace.last.Args[0])
		})
	}
}

func existingFilterStore(t *testing.T, provider string, pool *pgxpool.Pool, e embeddings.Embedder, k int) vectorstores.VectorStore {
	t.Helper()
	if provider == "cloudsql" {
		store, err := cloudsql.NewVectorStore(
			cloudsqlutil.PostgresEngine{Pool: pool}, e, "docs",
			cloudsql.WithSchemaName("pg_temp"), cloudsql.WithK(k),
			cloudsql.WithMetadataColumns([]string{"area", "City"}),
		)
		require.NoError(t, err)
		return &store
	}
	store, err := alloydb.NewVectorStore(
		alloydbutil.PostgresEngine{Pool: pool}, e, "docs",
		alloydb.WithSchemaName("pg_temp"), alloydb.WithK(k),
		alloydb.WithMetadataColumns([]string{"area", "City"}),
	)
	require.NoError(t, err)
	return &store
}

func docContents(docs []schema.Document) string {
	var got string
	for _, doc := range docs {
		got += doc.PageContent
	}
	return got
}

func filterStore(t *testing.T, provider string, pool *pgxpool.Pool, e embeddings.Embedder, column string) vectorstores.VectorStore {
	t.Helper()
	if provider == "cloudsql" {
		engine := cloudsqlutil.PostgresEngine{Pool: pool}
		err := engine.InitVectorstoreTable(t.Context(), cloudsqlutil.VectorstoreTableOptions{
			SchemaName: "pg_temp", TableName: "docs", VectorSize: 3,
			StoreMetadata: column != "", MetadataJSONColumn: column,
			MetadataColumns: []cloudsqlutil.Column{{Name: "area", DataType: "int"}, {Name: "City", DataType: "text"}},
		})
		require.NoError(t, err)
		opts := []cloudsql.VectorStoreOption{
			cloudsql.WithSchemaName("pg_temp"), cloudsql.WithK(2),
			cloudsql.WithMetadataColumns([]string{"area", "City"}),
		}
		if column != "langchain_metadata" {
			opts = append(opts, cloudsql.WithMetadataJSONColumn(column))
		}
		store, err := cloudsql.NewVectorStore(engine, e, "docs", opts...)
		require.NoError(t, err)
		return &store
	}
	engine := alloydbutil.PostgresEngine{Pool: pool}
	err := engine.InitVectorstoreTable(t.Context(), alloydbutil.VectorstoreTableOptions{
		SchemaName: "pg_temp", TableName: "docs", VectorSize: 3,
		StoreMetadata: column != "", MetadataJSONColumn: column,
		MetadataColumns: []alloydbutil.Column{{Name: "area", DataType: "int"}, {Name: "City", DataType: "text"}},
	})
	require.NoError(t, err)
	opts := []alloydb.VectorStoreOption{
		alloydb.WithSchemaName("pg_temp"), alloydb.WithK(2),
		alloydb.WithMetadataColumns([]string{"area", "City"}),
	}
	if column != "langchain_metadata" {
		opts = append(opts, alloydb.WithMetadataJSONColumn(column))
	}
	store, err := alloydb.NewVectorStore(engine, e, "docs", opts...)
	require.NoError(t, err)
	return &store
}

func filterDocs() []schema.Document {
	return []schema.Document{
		{PageContent: "A", Metadata: map[string]any{
			"area": 1200, "City": "Tokyo", "kind": "city", "version": 7, "featured": true,
			"rating": 1.5, "zone.name": "east", "owner's city": "O'Fallon", "tag": nil,
		}},
		{PageContent: "B", Metadata: map[string]any{
			"area": 1800, "City": "Kyoto", "kind": "city", "version": "7", "featured": false,
			"zone": map[string]any{"name": "east"},
		}},
		{PageContent: "C", Metadata: map[string]any{"area": 1700, "City": "Tokyo", "kind": "park"}},
	}
}

type fixedEmbedder struct{ calls int }

func (*fixedEmbedder) EmbedDocuments(context.Context, []string) ([][]float32, error) {
	return [][]float32{{1, 0, 0}, {0.8, 0.6, 0}, {0, 1, 0}}, nil
}

func (e *fixedEmbedder) EmbedQuery(context.Context, string) ([]float32, error) {
	e.calls++
	return []float32{1, 0, 0}, nil
}

type queryTrace struct {
	calls int
	last  pgx.TraceQueryStartData
}

func (tr *queryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	tr.calls++
	tr.last = data
	return ctx
}

func (*queryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type filterTest struct {
	store    vectorstores.VectorStore
	column   string
	embedder fixedEmbedder
	trace    queryTrace
}

func (f *filterTest) search(t *testing.T, filter any, want string) []schema.Document {
	t.Helper()
	calls, queries := f.embedder.calls, f.trace.calls
	m, _ := filter.(map[string]any)
	before := maps.Clone(m)
	docs, err := f.store.SimilaritySearch(t.Context(), "query", 0, vectorstores.WithFilters(filter))
	require.NoError(t, err, "filter %#v", filter)
	require.Equal(t, before, m)
	require.Equal(t, calls+1, f.embedder.calls)
	require.Equal(t, queries+1, f.trace.calls)
	require.NotEmpty(t, f.trace.last.Args)
	require.Equal(t, 2, f.trace.last.Args[0])
	require.Contains(t, f.trace.last.SQL, "LIMIT $1::int")
	var got string
	for _, doc := range docs {
		got += doc.PageContent
		if f.column == "" {
			require.Equal(t, map[string]any{}, doc.Metadata)
		}
	}
	require.Equal(t, want, got, "filter %#v", filter)
	return docs
}

func (f *filterTest) checkFilters(t *testing.T) {
	t.Helper()
	for _, filter := range []any{nil, "", " \n\t", map[string]any(nil), map[string]any{}} {
		docs := f.search(t, filter, "AB")
		require.InDelta(t, 0, docs[0].Score, 1e-6)
		require.InDelta(t, 0.2, docs[1].Score, 1e-6)
		if f.column != "" {
			require.Equal(t, "city", docs[0].Metadata["kind"])
		}
		require.NotContains(t, f.trace.last.SQL, "WHERE")
		require.Equal(t, []any{2}, f.trace.last.Args)
	}
	f.search(t, `"area" > 1500`, "BC")
	f.search(t, map[string]any{"City": "Tokyo"}, "AC")
	f.search(t, map[string]any{"area": 1800}, "B")
	f.search(t, map[string]any{"City": "Tokyo", "area": 1800}, "")
}

func (f *filterTest) checkInvalid(t *testing.T) {
	t.Helper()
	invalid := []any{
		[]string{"area"}, map[string]string{"City": "Tokyo"}, map[string]any{"City": nil},
		map[string]any{"area": []int{1}}, map[string]any{"kind": map[string]any{}},
		map[string]any{"area": math.Inf(1)}, map[string]any{"kind": math.NaN()},
	}
	if f.column == "" {
		invalid = append(invalid, map[string]any{"kind": "city"})
	}
	for _, filter := range invalid {
		calls, queries := f.embedder.calls, f.trace.calls
		_, err := f.store.SimilaritySearch(t.Context(), "query", 0, vectorstores.WithFilters(filter))
		require.Error(t, err, "filter %#v", filter)
		require.Equal(t, calls, f.embedder.calls)
		require.Equal(t, queries, f.trace.calls)
	}
}

func (f *filterTest) checkJSON(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	f.search(t, map[string]any{"kind": "city", "area": 1800}, "B")
	first := f.trace.last
	require.Equal(t, []any{2, 1800, "kind", json.RawMessage(`"city"`)}, first.Args)
	f.search(t, map[string]any{"area": 1800, "kind": "city"}, "B")
	require.Equal(t, first, f.trace.last)
	f.search(t, map[string]any{"version": 7}, "A")
	f.search(t, map[string]any{"version": "7"}, "B")
	f.search(t, map[string]any{"featured": true}, "A")
	f.search(t, map[string]any{"featured": false}, "B")
	f.search(t, map[string]any{"rating": 1.5}, "A")
	f.search(t, map[string]any{"zone.name": "east"}, "A")
	f.search(t, map[string]any{"owner's city": "O'Fallon"}, "A")
	f.search(t, map[string]any{"missing": false}, "")
	f.search(t, map[string]any{"tag": "null"}, "")

	// A conflicting JSON copy must lose to the dedicated column.
	ident := pgx.Identifier{f.column}.Sanitize()
	_, err := pool.Exec(t.Context(), `UPDATE pg_temp.docs SET `+ident+` = $1 WHERE content = 'A'`, json.RawMessage(`{"area":1800}`))
	require.NoError(t, err)
	f.search(t, map[string]any{"area": 1800}, "B")
	_, err = pool.Exec(t.Context(), `UPDATE pg_temp.docs SET `+ident+` = NULL WHERE content = 'B'`)
	require.NoError(t, err)
	docs := f.search(t, map[string]any{"area": 1800}, "B")
	require.Equal(t, map[string]any{}, docs[0].Metadata)
}
