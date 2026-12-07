package v2_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	oldentity "github.com/milvus-io/milvus-sdk-go/v2/entity"
	"github.com/milvus-io/milvus/client/v2/entity"
	"github.com/milvus-io/milvus/client/v2/index"
	"github.com/milvus-io/milvus/client/v2/milvusclient"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	tcmilvus "github.com/testcontainers/testcontainers-go/modules/milvus"
	"github.com/tmc/langchaingo/embeddings"
	"github.com/tmc/langchaingo/internal/httprr"
	"github.com/tmc/langchaingo/internal/testutil/testctr"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/vectorstores"
	milvusv2 "github.com/tmc/langchaingo/vectorstores/milvus/v2"
)

// createOpenAIEmbedder creates an OpenAI embedder with httprr support for testing.
func createOpenAIEmbedder(t *testing.T) (llms.Model, *embeddings.EmbedderImpl) {
	t.Helper()
	httprr.SkipIfNoCredentialsAndRecordingMissing(t, "OPENAI_API_KEY")

	rr := httprr.OpenForTest(t, http.DefaultTransport)
	llm, err := openai.New(openai.WithHTTPClient(rr.Client()))
	require.NoError(t, err)

	e, err := embeddings.NewEmbedder(llm)
	require.NoError(t, err)

	return llm, e
}

func getTestStore(t *testing.T, ctx context.Context, e *embeddings.EmbedderImpl, opts ...milvusv2.Option) (milvusv2.Store, error) {
	t.Helper()
	testctr.SkipIfDockerNotAvailable(t)

	url := os.Getenv("MILVUS_URL")
	if url == "" {
		milvusContainer, err := tcmilvus.Run(ctx, "milvusdb/milvus:v2.4.0", testcontainers.WithLogger(tclog.TestLogger(t)))
		if err != nil {
			t.Skipf("Failed to start milvus container: %s", err)
		}
		t.Cleanup(func() {
			if err := milvusContainer.Terminate(context.Background()); err != nil {
				t.Logf("Failed to terminate milvus container: %v", err)
			}
		})

		url, err = milvusContainer.ConnectionString(ctx)
		if err != nil {
			t.Skipf("Failed to get milvus container endpoint: %s", err)
		}
	}

	// Test both v1 and v2 config compatibility
	var config interface{}
	if strings.Contains(t.Name(), "V1Config") {
		// Test v1 config compatibility
		config = client.Config{
			Address: url,
		}
	} else {
		// Test v2 config
		config = milvusclient.ClientConfig{
			Address: url,
		}
	}

	idx := index.NewAutoIndex(entity.L2)
	opts = append(
		opts,
		milvusv2.WithEmbedder(e),
		milvusv2.WithIndex(idx))
	return milvusv2.New(
		ctx,
		config,
		opts...,
	)
}

func TestV2ConfigCompatibility(t *testing.T) {
	ctx := context.Background()
	_, e := createOpenAIEmbedder(t)

	_, err := getTestStore(t, ctx, e, milvusv2.WithCollectionName("test_v2_config"))
	require.NoError(t, err)
}

func TestV1ConfigCompatibility(t *testing.T) {
	ctx := context.Background()
	_, e := createOpenAIEmbedder(t)

	_, err := getTestStore(t, ctx, e, milvusv2.WithCollectionName("test_v1_config"))
	require.NoError(t, err)
}

func TestV1IndexCompatibility(t *testing.T) {
	ctx := context.Background()
	_, e := createOpenAIEmbedder(t)

	// Create v1 index and test conversion
	v1Index, err := oldentity.NewIndexAUTOINDEX(oldentity.L2)
	require.NoError(t, err)

	_, err = getTestStore(t, ctx, e,
		milvusv2.WithCollectionName("test_v1_index"),
		milvusv2.WithIndexV1(v1Index),
	)
	require.NoError(t, err)
}

func TestOptionFunctionsCompatibility(t *testing.T) {
	ctx := context.Background()
	_, e := createOpenAIEmbedder(t)

	// Test all option functions work
	_, err := getTestStore(t, ctx, e,
		milvusv2.WithCollectionName("test_options"),
		milvusv2.WithPartitionName("test_partition"),
		milvusv2.WithTextField("content"),
		milvusv2.WithMetaField("metadata"),
		milvusv2.WithVectorField("embedding"),
		milvusv2.WithPrimaryField("id"),
		milvusv2.WithMaxTextLength(1000),
		milvusv2.WithShards(2),
		milvusv2.WithEF(20),
		milvusv2.WithMetricType(entity.L2),
		milvusv2.WithDropOld(),
		milvusv2.WithSkipFlushOnWrite(),
	)
	require.NoError(t, err)
}

func TestAddDocuments(t *testing.T) {
	ctx := context.Background()
	_, e := createOpenAIEmbedder(t)

	store, err := getTestStore(t, ctx, e, milvusv2.WithCollectionName("test_add_docs"))
	require.NoError(t, err)

	docs := []schema.Document{
		{PageContent: "Document 1", Metadata: map[string]any{"source": "test1"}},
		{PageContent: "Document 2", Metadata: map[string]any{"source": "test2"}},
	}

	_, err = store.AddDocuments(ctx, docs)
	require.NoError(t, err)
}

func TestSimilaritySearch(t *testing.T) {
	ctx := context.Background()
	_, e := createOpenAIEmbedder(t)

	store, err := getTestStore(t, ctx, e, milvusv2.WithCollectionName("test_search"))
	require.NoError(t, err)

	// Add some documents first
	docs := []schema.Document{
		{PageContent: "The quick brown fox", Metadata: map[string]any{"type": "animal"}},
		{PageContent: "Jumps over the lazy dog", Metadata: map[string]any{"type": "action"}},
	}

	_, err = store.AddDocuments(ctx, docs)
	require.NoError(t, err)

	// Perform similarity search
	results, err := store.SimilaritySearch(ctx, "fox", 1)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Contains(t, results[0].PageContent, "fox")
}

func TestVectorStoreInterface(t *testing.T) {
	ctx := context.Background()
	_, e := createOpenAIEmbedder(t)

	store, err := getTestStore(t, ctx, e, milvusv2.WithCollectionName("test_interface"))
	require.NoError(t, err)

	// Verify it implements the VectorStore interface
	var _ vectorstores.VectorStore = store
}
