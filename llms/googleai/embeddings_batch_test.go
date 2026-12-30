package googleai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	geminiBatchLimit = 100
	batchReplayDim   = 8
)

// deterministicEmbedding returns a distinct, deterministic vector in [-0.5, 0.5]
// for (index, dim). vals[0] uniquely encodes index so any reordering fails.
func deterministicEmbedding(index, dim int) []float32 {
	vals := make([]float32, dim)
	for d := range vals {
		sign := float32(1)
		if (index+d)%2 == 1 {
			sign = -1
		}
		units := ((index+1)*13 + (d+1)*7) % 5000
		if units == 0 {
			units = 1
		}
		vals[d] = sign * float32(units) / 10000
	}
	if dim > 0 {
		vals[0] = float32(index+1) / 1000
	}
	return vals
}

func decodeBatchEmbedRequest(t *testing.T, body []byte, wantModel string) []string {
	t.Helper()
	var payload struct {
		Model    string `json:"model"`
		Requests []struct {
			Model   string `json:"model"`
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"requests"`
	}
	require.NoError(t, json.Unmarshal(body, &payload))
	require.Equal(t, wantModel, payload.Model)
	texts := make([]string, len(payload.Requests))
	for i, r := range payload.Requests {
		require.Equal(t, wantModel, r.Model, "sub-request %d model", i)
		require.Len(t, r.Content.Parts, 1, "sub-request %d parts", i)
		texts[i] = r.Content.Parts[0].Text
	}
	return texts
}

func encodeBatchEmbedResponse(t *testing.T, vectors [][]float32) []byte {
	t.Helper()
	type entry struct {
		Values []float32 `json:"values"`
	}
	resp := struct {
		Embeddings []entry `json:"embeddings"`
	}{Embeddings: make([]entry, len(vectors))}
	for i, v := range vectors {
		resp.Embeddings[i] = entry{Values: v}
	}
	data, err := json.Marshal(resp)
	require.NoError(t, err)
	return data
}

func jsonResponse(req *http.Request, status int, body []byte) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"application/json; charset=UTF-8"}},
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}
}

func newOfflineEmbeddingClient(t *testing.T, rt http.RoundTripper) *GoogleAI {
	t.Helper()
	client, err := New(context.Background(),
		WithRest(),
		WithAPIKey("test-api-key"),
		WithHTTPClient(&http.Client{Transport: rt}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestCreateEmbeddingBatchingAndOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		numTexts  int
		wantSizes []int
	}{
		{"empty", 0, nil},
		{"single", 1, []int{1}},
		{"exact limit", 100, []int{100}},
		{"limit plus one", 101, []int{100, 1}},
		{"three batches", 205, []int{100, 100, 5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			texts := make([]string, tt.numTexts)
			for i := range texts {
				texts[i] = fmt.Sprintf("doc-%03d", i)
			}
			// Repeat text across a batch boundary to prove positional order.
			if tt.numTexts > geminiBatchLimit {
				texts[geminiBatchLimit] = texts[0]
			}

			var batchSizes []int
			seenTexts := make([]string, 0, tt.numTexts)
			rt := hardeningRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				batchTexts := decodeBatchEmbedRequest(t, body, "models/gemini-embedding-001")
				require.LessOrEqual(t, len(batchTexts), geminiBatchLimit)

				offset := len(seenTexts)
				vectors := make([][]float32, len(batchTexts))
				for i := range batchTexts {
					vectors[i] = deterministicEmbedding(offset+i, batchReplayDim)
				}
				batchSizes = append(batchSizes, len(batchTexts))
				seenTexts = append(seenTexts, batchTexts...)
				return jsonResponse(req, http.StatusOK, encodeBatchEmbedResponse(t, vectors)), nil
			})

			got, err := newOfflineEmbeddingClient(t, rt).CreateEmbedding(context.Background(), texts)
			require.NoError(t, err)
			assert.Equal(t, tt.wantSizes, batchSizes)
			assert.Equal(t, texts, seenTexts)
			require.Len(t, got, tt.numTexts)
			for i, vec := range got {
				assert.Equal(t, deterministicEmbedding(i, batchReplayDim), vec, "index %d", i)
			}
		})
	}
}

func TestCreateEmbeddingDimensions(t *testing.T) {
	t.Parallel()

	const total = 101 // crosses the 100-item batch boundary (100 + 1)
	texts := make([]string, total)
	for i := range texts {
		texts[i] = fmt.Sprintf("dim-%03d", i)
	}
	for _, dim := range []int{8, 768, 3072} {
		t.Run(fmt.Sprintf("dim_%d", dim), func(t *testing.T) {
			t.Parallel()
			offset := 0
			rt := hardeningRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				batchTexts := decodeBatchEmbedRequest(t, body, "models/gemini-embedding-001")
				vectors := make([][]float32, len(batchTexts))
				for i := range batchTexts {
					vectors[i] = deterministicEmbedding(offset+i, dim)
				}
				offset += len(batchTexts)
				return jsonResponse(req, http.StatusOK, encodeBatchEmbedResponse(t, vectors)), nil
			})

			got, err := newOfflineEmbeddingClient(t, rt).CreateEmbedding(context.Background(), texts)
			require.NoError(t, err)
			require.Len(t, got, total)
			for i, vec := range got {
				require.Len(t, vec, dim, "index %d", i)
				want := deterministicEmbedding(i, dim)
				assert.Equal(t, want[0], vec[0])
				assert.Equal(t, want[dim-1], vec[dim-1])
			}
		})
	}
}

func TestCreateEmbeddingErrors(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusBadRequest, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
			t.Parallel()
			rt := hardeningRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return jsonResponse(req, status, []byte(`{"error":{"message":"boom"}}`)), nil
			})
			got, err := newOfflineEmbeddingClient(t, rt).CreateEmbedding(context.Background(), []string{"a"})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "failed to create embeddings")
			assert.Nil(t, got)
		})
	}

	t.Run("mid_batch_failure", func(t *testing.T) {
		t.Parallel()
		texts := make([]string, 205)
		for i := range texts {
			texts[i] = fmt.Sprintf("fail-%03d", i)
		}
		calls := 0
		rt := hardeningRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				vectors := make([][]float32, geminiBatchLimit)
				for i := range vectors {
					vectors[i] = deterministicEmbedding(i, batchReplayDim)
				}
				return jsonResponse(req, http.StatusOK, encodeBatchEmbedResponse(t, vectors)), nil
			}
			return jsonResponse(req, http.StatusInternalServerError, []byte(`{"error":{"message":"batch 2 failed"}}`)), nil
		})
		got, err := newOfflineEmbeddingClient(t, rt).CreateEmbedding(context.Background(), texts)
		require.Error(t, err)
		assert.Nil(t, got)
		assert.Equal(t, 2, calls)
	})

	t.Run("context_canceled_mid_batch", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		texts := make([]string, 101)
		rt := hardeningRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if err := req.Context().Err(); err != nil {
				return nil, err
			}
			vectors := make([][]float32, geminiBatchLimit)
			for i := range vectors {
				vectors[i] = deterministicEmbedding(i, batchReplayDim)
			}
			cancel()
			return jsonResponse(req, http.StatusOK, encodeBatchEmbedResponse(t, vectors)), nil
		})
		got, err := newOfflineEmbeddingClient(t, rt).CreateEmbedding(ctx, texts)
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, got)
	})

	t.Run("malformed_json", func(t *testing.T) {
		t.Parallel()
		rt := hardeningRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return jsonResponse(req, http.StatusOK, []byte(`{"embeddings":[`)), nil
		})
		got, err := newOfflineEmbeddingClient(t, rt).CreateEmbedding(context.Background(), []string{"a"})
		require.Error(t, err)
		assert.Nil(t, got)
	})

	t.Run("empty_and_mismatched_response", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			body string
			want int
		}{
			{"empty_object", `{}`, 0},
			{"mismatched_count", string(encodeBatchEmbedResponse(t, [][]float32{deterministicEmbedding(0, batchReplayDim)})), 1},
		} {
			rt := hardeningRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return jsonResponse(req, http.StatusOK, []byte(tc.body)), nil
			})
			got, err := newOfflineEmbeddingClient(t, rt).CreateEmbedding(context.Background(), []string{"a", "b"})
			require.NoError(t, err, tc.name)
			assert.Len(t, got, tc.want, tc.name)
		}
	})
}
