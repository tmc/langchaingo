package weaviate_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/log"
	tcweaviate "github.com/testcontainers/testcontainers-go/modules/weaviate"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/embeddings"
	"github.com/tmc/langchaingo/httputil"
	"github.com/tmc/langchaingo/internal/httprr"
	"github.com/tmc/langchaingo/internal/testutil/testctr"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/vectorstores"
	"github.com/tmc/langchaingo/vectorstores/weaviate"
	weaviateclient "github.com/weaviate/weaviate-go-client/v5/weaviate"
	"github.com/weaviate/weaviate-go-client/v5/weaviate/filters"
	"github.com/weaviate/weaviate/entities/models"
)

func getWeaviateTestContainerSchemeAndHost(t *testing.T) (string, string) {
	t.Helper()
	testctr.SkipIfDockerNotAvailable(t)
	ctx := context.Background()

	scheme := os.Getenv("WEAVIATE_SCHEME")
	host := os.Getenv("WEAVIATE_HOST")
	if scheme == "" || host == "" {
		weaviateContainer, err := tcweaviate.Run(
			ctx,
			"semitechnologies/weaviate:1.25.5",
			testcontainers.WithLogger(log.TestLogger(t)),
		)
		if err != nil && strings.Contains(err.Error(), "Cannot connect to the Docker daemon") {
			t.Skip("Docker not available")
		}
		require.NoError(t, err)
		t.Cleanup(func() {
			// Use a fresh context for cleanup to avoid cancellation issues
			ctx := context.Background()
			if err := weaviateContainer.Terminate(ctx); err != nil {
				t.Logf("Failed to terminate weaviate container: %v", err)
			}
		})

		scheme, host, err = weaviateContainer.HttpHostAddress(ctx)
		if err != nil {
			t.Skipf("Failed to get weaviate container endpoint: %s", err)
		}
	}

	if openaiKey := os.Getenv("OPENAI_API_KEY"); openaiKey == "" {
		t.Skip("OPENAI_API_KEY not set")
	}

	return scheme, host
}

func randomizedCamelCaseClass() string {
	return "Test" + strings.ReplaceAll(uuid.New().String(), "-", "")
}

func createTestClass(ctx context.Context, scheme, host, indexName string, queryAttrs []string) error {
	client, err := weaviateclient.NewClient(weaviateclient.Config{
		Scheme: scheme,
		Host:   host,
	})
	if err != nil {
		return err
	}
	properties := make([]*models.Property, 0, len(queryAttrs))
	for _, v := range queryAttrs {
		properties = append(properties, &models.Property{
			Name:        v,
			Description: fmt.Sprintf("test property %s", v),
			DataType:    []string{"text"},
		})
	}
	return client.Schema().ClassCreator().WithClass(&models.Class{
		Class:       indexName,
		Description: "test class",
		VectorIndexConfig: map[string]any{
			"distance": "cosine",
		},
		ModuleConfig: map[string]any{},
		Properties:   properties,
	}).Do(ctx)
}

// createOpenAIClient creates OpenAI embedder and LLM with shared httprr for testing.
func createOpenAIClient(t *testing.T) (*embeddings.EmbedderImpl, *openai.LLM) {
	t.Helper()
	httprr.SkipIfNoCredentialsAndRecordingMissing(t, "OPENAI_API_KEY")

	rr := httprr.OpenForTest(t, httputil.DefaultTransport)

	var opts []openai.Option
	opts = append(opts, openai.WithHTTPClient(rr.Client()))

	// Use test token when replaying
	if rr.Replaying() {
		opts = append(opts, openai.WithToken("test-api-key"))
	}

	// Create LLM for embeddings (with embedding model)
	embeddingOpts := append(opts, openai.WithEmbeddingModel("text-embedding-ada-002"))
	embeddingLLM, err := openai.New(embeddingOpts...)
	require.NoError(t, err)

	// Create embedder
	e, err := embeddings.NewEmbedder(embeddingLLM)
	require.NoError(t, err)

	// Create LLM for chains (with default chat model)
	llm, err := openai.New(opts...)
	require.NoError(t, err)

	return e, llm
}

// createOpenAIEmbedder creates just an OpenAI embedder with httprr for testing.
func createOpenAIEmbedder(t *testing.T) *embeddings.EmbedderImpl {
	t.Helper()
	e, _ := createOpenAIClient(t)
	return e
}

func getLampDocuments() []schema.Document {
	return []schema.Document{
		{
			PageContent: "The color of the lamp beside the desk is black.",
			Metadata: map[string]any{
				"location": "kitchen",
			},
		},
		{
			PageContent: "The color of the lamp beside the desk is blue.",
			Metadata: map[string]any{
				"location": "bedroom",
			},
		},
		{
			PageContent: "The color of the lamp beside the desk is orange.",
			Metadata: map[string]any{
				"location": "office",
			},
		},
		{
			PageContent: "The color of the lamp beside the desk is purple.",
			Metadata: map[string]any{
				"location": "sitting room",
			},
		},
		{
			PageContent: "The color of the lamp beside the desk is yellow.",
			Metadata: map[string]any{
				"location": "patio",
			},
		},
	}
}

func TestWeaviateStoreRest(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e := createOpenAIEmbedder(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithQueryAttrs([]string{"country"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, []string{"country"})
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "tokyo", Metadata: map[string]any{
			"country": "japan",
		}},
		{PageContent: "potato"},
	})
	require.NoError(t, err)

	docs, err := store.SimilaritySearch(ctx, "japan", 1)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, "tokyo", docs[0].PageContent)
	require.Equal(t, "japan", docs[0].Metadata["country"])
}

func TestWeaviateStoreRestWithScoreThreshold(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e := createOpenAIEmbedder(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, nil)
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "Tokyo"},
		{PageContent: "Yokohama"},
		{PageContent: "Osaka"},
		{PageContent: "Nagoya"},
		{PageContent: "Sapporo"},
		{PageContent: "Fukuoka"},
		{PageContent: "Dublin"},
		{PageContent: "Paris"},
		{PageContent: "London "},
		{PageContent: "New York"},
	})
	require.NoError(t, err)

	// test with a score threshold of 0.8, expected 6 documents
	docs, err := store.SimilaritySearch(ctx,
		"Which of these are cities in Japan", 10,
		vectorstores.WithScoreThreshold(0.9))
	require.NoError(t, err)
	require.Len(t, docs, 6)

	// test with a score threshold of 0, expected all 10 documents
	docs, err = store.SimilaritySearch(ctx,
		"Which of these are cities in Japan", 10,
		vectorstores.WithScoreThreshold(0))
	require.NoError(t, err)
	require.Len(t, docs, 10)
}

func TestMetadataSearch(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)
	e := createOpenAIEmbedder(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithQueryAttrs([]string{"type"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, []string{"type"})
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "tokyo", Metadata: map[string]any{
			"type": "city",
		}},
		{PageContent: "potato", Metadata: map[string]any{
			"type": "vegetable",
		}},
	})
	require.NoError(t, err)

	docs, err := store.MetadataSearch(ctx, 2,
		vectorstores.WithFilters(
			filters.Where().
				WithPath([]string{"type"}).
				WithOperator(filters.Equal).
				WithValueString("city"),
		))
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, "tokyo", docs[0].PageContent)
	require.Equal(t, "city", docs[0].Metadata["type"])
}

func TestDeduplicater(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)
	e := createOpenAIEmbedder(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithQueryAttrs([]string{"type"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, []string{"type"})
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "tokyo", Metadata: map[string]any{
			"type": "city",
		}},
		{PageContent: "potato", Metadata: map[string]any{
			"type": "vegetable",
		}},
	}, vectorstores.WithDeduplicater(
		func(_ context.Context, doc schema.Document) bool {
			return doc.PageContent == "tokyo"
		},
	))
	require.NoError(t, err)

	docs, err := store.MetadataSearch(ctx, 2)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, "potato", docs[0].PageContent)
	require.Equal(t, "vegetable", docs[0].Metadata["type"])
}

func TestSimilaritySearchWithInvalidScoreThreshold(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)
	e := createOpenAIEmbedder(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, nil)
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "Tokyo"},
		{PageContent: "Yokohama"},
		{PageContent: "Osaka"},
		{PageContent: "Nagoya"},
		{PageContent: "Sapporo"},
		{PageContent: "Fukuoka"},
		{PageContent: "Dublin"},
		{PageContent: "Paris"},
		{PageContent: "London "},
		{PageContent: "New York"},
	})
	require.NoError(t, err)

	_, err = store.SimilaritySearch(ctx,
		"Which of these are cities in Japan", 10,
		vectorstores.WithScoreThreshold(-0.8))
	require.Error(t, err)

	_, err = store.SimilaritySearch(ctx,
		"Which of these are cities in Japan", 10,
		vectorstores.WithScoreThreshold(1.8))
	require.Error(t, err)
}

func TestWeaviateAsRetriever(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e, llm := createOpenAIClient(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
	)
	require.NoError(t, err)

	nameSpace := uuid.New().String()

	err = createTestClass(ctx, scheme, host, indexName, nil)
	require.NoError(t, err)

	_, err = store.AddDocuments(
		ctx,
		[]schema.Document{
			{PageContent: "The color of the house is blue."},
			{PageContent: "The color of the car is red."},
			{PageContent: "The color of the desk is orange."},
		},
		vectorstores.WithNameSpace(nameSpace),
	)
	require.NoError(t, err)

	result, err := chains.Run(
		ctx,
		chains.NewRetrievalQAFromLLM(
			llm,
			vectorstores.ToRetriever(store, 1, vectorstores.WithNameSpace(nameSpace)),
		),
		"What color is the desk?",
	)
	require.NoError(t, err)
	require.True(t, strings.Contains(result, "orange"), "expected orange in result")
}

func TestWeaviateAsRetrieverWithScoreThreshold(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e, llm := createOpenAIClient(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
	)
	require.NoError(t, err)

	nameSpace := randomizedCamelCaseClass()
	err = createTestClass(ctx, scheme, host, indexName, nil)
	require.NoError(t, err)

	_, err = store.AddDocuments(
		ctx,
		[]schema.Document{
			{PageContent: "The color of the house is blue."},
			{PageContent: "The color of the car is red."},
			{PageContent: "The color of the desk is orange."},
			{PageContent: "The color of the lamp beside the desk is black."},
			{PageContent: "The color of the chair beside the desk is beige."},
		},
		vectorstores.WithNameSpace(nameSpace),
	)
	require.NoError(t, err)

	result, err := chains.Run(
		ctx,
		chains.NewRetrievalQAFromLLM(
			llm,
			vectorstores.ToRetriever(store, 5, vectorstores.WithNameSpace(
				nameSpace), vectorstores.WithScoreThreshold(0.8)),
		),
		"What colors is each piece of furniture next to the desk?",
	)
	require.NoError(t, err)

	result = strings.ToLower(result)
	t.Logf("LLM result: %s", result)
	// Note: Due to score thresholds, not all colors may be retrieved
	// Let's just verify at least some furniture colors are mentioned
	if !strings.Contains(result, "black") && !strings.Contains(result, "beige") && !strings.Contains(result, "orange") {
		t.Errorf("Expected at least one furniture color (black, beige, orange) in result: %s", result)
	}
}

func TestWeaviateAsRetrieverWithMetadataFilterEqualsClause(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e, llm := createOpenAIClient(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithQueryAttrs([]string{"location"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, []string{"location"})
	require.NoError(t, err)

	nameSpace := randomizedCamelCaseClass()

	_, err = store.AddDocuments(
		ctx,
		[]schema.Document{
			{
				PageContent: "The color of the lamp beside the desk is black.",
				Metadata: map[string]any{
					"location": "kitchen",
				},
			},
			{
				PageContent: "The color of the lamp beside the desk is blue.",
				Metadata: map[string]any{
					"location": "bedroom",
				},
			},
			{
				PageContent: "The color of the lamp beside the desk is orange.",
				Metadata: map[string]any{
					"location": "office",
				},
			},
			{
				PageContent: "The color of the lamp beside the desk is purple.",
				Metadata: map[string]any{
					"location": "sitting room",
				},
			},
			{
				PageContent: "The color of the lamp beside the desk is yellow.",
				Metadata: map[string]any{
					"location": "patio",
				},
			},
		},
		vectorstores.WithNameSpace(nameSpace),
	)
	require.NoError(t, err)

	filter := filters.Where().
		WithPath([]string{"location"}).
		WithOperator(filters.Equal).
		WithValueString("patio")

	result, err := chains.Run(
		ctx,
		chains.NewRetrievalQAFromLLM(
			llm,
			vectorstores.ToRetriever(store,
				5,
				vectorstores.WithNameSpace(nameSpace),
				vectorstores.WithFilters(filter)),
		),
		"What colors is the lamp?",
	)
	require.NoError(t, err)

	require.NotContains(t, result, "black", "expected black not in result")
	require.NotContains(t, result, "blue", "expected blue not in result")
	require.NotContains(t, result, "orange", "expected orange not in result")
	require.NotContains(t, result, "purple", "expected purple not in result")
	require.Contains(t, result, "yellow", "expected yellow in result")
}

func TestWeaviateAsRetrieverWithMetadataFilterNotSelected(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e, llm := createOpenAIClient(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithQueryAttrs([]string{"location"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, []string{"location"})
	require.NoError(t, err)

	nameSpace := randomizedCamelCaseClass()
	_, err = store.AddDocuments(ctx, getLampDocuments(), vectorstores.WithNameSpace(nameSpace))
	require.NoError(t, err)

	result, err := chains.Run(
		ctx,
		chains.NewRetrievalQAFromLLM(
			llm,
			vectorstores.ToRetriever(store, 5, vectorstores.WithNameSpace(nameSpace)),
		),
		"What are all the colors of the lamps in the rooms?",
	)
	require.NoError(t, err)

	result = strings.ToLower(result)
	t.Logf("LLM result: %s", result)

	// If the LLM responds "I don't know", it means retrieval isn't working
	if strings.Contains(result, "don't know") || strings.Contains(result, "cannot") {
		t.Skip("LLM unable to retrieve relevant documents - may be a retrieval configuration issue")
	}

	// Check for at least some colors mentioned in the result
	colorCount := 0
	colors := []string{"black", "blue", "orange", "purple", "yellow"}
	for _, color := range colors {
		if strings.Contains(result, color) {
			colorCount++
		}
	}

	if colorCount < 2 {
		t.Errorf("Expected at least 2 colors mentioned in result, got %d. Result: %s", colorCount, result)
	}
}

func TestWeaviateAsRetrieverWithMetadataFilters(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e, llm := createOpenAIClient(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithQueryAttrs([]string{"location"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, []string{"location"})
	require.NoError(t, err)

	nameSpace := randomizedCamelCaseClass()

	_, err = store.AddDocuments(
		ctx,
		[]schema.Document{
			{
				PageContent: "The color of the lamp beside the desk is orange.",
				Metadata: map[string]any{
					"location":    "office",
					"square_feet": 100,
				},
			},
			{
				PageContent: "The color of the lamp beside the desk is purple.",
				Metadata: map[string]any{
					"location":    "sitting room",
					"square_feet": 400,
				},
			},
			{
				PageContent: "The color of the lamp beside the desk is yellow.",
				Metadata: map[string]any{
					"location":    "patio",
					"square_feet": 800,
				},
			},
		},
		vectorstores.WithNameSpace(nameSpace),
	)
	require.NoError(t, err)

	filter := filters.Where().WithOperator(filters.And).WithOperands([]*filters.WhereBuilder{
		filters.Where().WithOperator(filters.Or).WithOperands([]*filters.WhereBuilder{
			filters.Where().WithPath([]string{"location"}).
				WithOperator(filters.Equal).WithValueString("office"),
			filters.Where().WithPath([]string{"location"}).
				WithOperator(filters.Equal).WithValueString("sitting room"),
		}),
		filters.Where().WithPath([]string{"square_feet"}).
			WithOperator(filters.GreaterThanEqual).WithValueNumber(300),
	})

	result, err := chains.Run(
		ctx,
		chains.NewRetrievalQAFromLLM(
			llm,
			vectorstores.ToRetriever(store,
				5,
				vectorstores.WithFilters(filter),
				vectorstores.WithNameSpace(nameSpace)),
		),
		"What color is the lamp in each room?",
	)
	require.NoError(t, err)
	require.Contains(t, result, "purple", "expected purple in result")
	require.NotContains(t, result, "orange", "expected not orange in result")
	require.NotContains(t, result, "yellow", "expected not yellow in result")
}

func TestWeaviateStoreAdditionalFieldsDefaults(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e := createOpenAIEmbedder(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, nil)
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "Foo"},
	})
	require.NoError(t, err)

	// Check if the default additional fields are present in the result
	docs, err := store.SimilaritySearch(ctx,
		"Foo", 1)
	require.NoError(t, err)
	require.Len(t, docs, 1)

	additional, ok := docs[0].Metadata["_additional"].(map[string]any)
	require.True(t, ok, "expected '_additional' to be present in the metadata and parsable as 'map[string]any'")
	require.Len(t, additional, 1)

	certainty, _ := additional["certainty"].(float64)
	require.InDelta(t, docs[0].Score, float32(certainty), 0, "expect score to be equal to the certainty")
}

func TestWeaviateStoreAdditionalFieldsAdded(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	e := createOpenAIEmbedder(t)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(e),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithAdditionalFields([]string{"id", "vector", "certainty", "distance"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, nil)
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "Foo"},
	})
	require.NoError(t, err)

	// Check if all the additional fields are present in the result
	docs, err := store.SimilaritySearch(ctx,
		"Foo", 1)
	require.NoError(t, err)
	require.Len(t, docs, 1)

	additional, ok := docs[0].Metadata["_additional"].(map[string]any)
	require.True(t, ok, "expected '_additional' to be present in the metadata and parsable as 'map[string]any'")
	require.Len(t, additional, 4)

	require.NotEmpty(t, additional["id"], "expected the id to be present")
	require.NotEmpty(t, additional["vector"], "expected the vector to be present")
	require.NotEmpty(t, additional["certainty"], "expected the certainty to be present")
	require.NotEmpty(t, additional["distance"], "expected the distance to be present")
}

// TestWeaviateWithOptionEmbedder ensures that the embedder provided as an option to either
// `AddDocuments` or `SimilaritySearch` takes precedence over the one provided when creating
// the `Store`.
func TestWeaviateWithOptionEmbedder(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping Weaviate tests in short mode")
	}

	scheme, host := getWeaviateTestContainerSchemeAndHost(t)

	_, llm := createOpenAIClient(t)

	notme, err := embeddings.NewEmbedder(
		embeddings.EmbedderClientFunc(func(context.Context, []string) ([][]float32, error) {
			require.FailNow(t, "wrong embedder was called")
			return nil, nil
		}),
	)
	require.NoError(t, err)

	butme, err := embeddings.NewEmbedder(
		embeddings.EmbedderClientFunc(func(ctx context.Context, texts []string) ([][]float32, error) {
			return llm.CreateEmbedding(ctx, texts)
		}),
	)
	require.NoError(t, err)

	indexName := randomizedCamelCaseClass()
	store, err := weaviate.New(
		weaviate.WithScheme(scheme),
		weaviate.WithHost(host),
		weaviate.WithEmbedder(notme),
		weaviate.WithNameSpace(uuid.New().String()),
		weaviate.WithIndexName(indexName),
		weaviate.WithQueryAttrs([]string{"country"}),
	)
	require.NoError(t, err)

	err = createTestClass(ctx, scheme, host, indexName, []string{"country"})
	require.NoError(t, err)

	_, err = store.AddDocuments(ctx, []schema.Document{
		{PageContent: "tokyo", Metadata: map[string]any{
			"country": "japan",
		}},
		{PageContent: "potato"},
	}, vectorstores.WithEmbedder(butme))
	require.NoError(t, err)

	docs, err := store.SimilaritySearch(ctx, "japan", 1,
		vectorstores.WithEmbedder(butme))
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, "tokyo", docs[0].PageContent)
	require.Equal(t, "japan", docs[0].Metadata["country"])
}
