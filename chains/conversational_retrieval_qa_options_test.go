package chains

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/memory"
)

func TestConversationalRetrievalQACondenseCallOptions(t *testing.T) {
	t.Parallel()
	requests := make(chan map[string]any, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- body
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"answer"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	model, err := openai.New(openai.WithToken("test-api-key"), openai.WithBaseURL(server.URL), openai.WithModel("default-model"))
	require.NoError(t, err)
	mem := memory.NewConversationBuffer()
	chain := NewConversationalRetrievalQAFromLLM(model, testConversationalRetriever{}, mem)
	for _, question := range []string{"first question", "follow-up question"} {
		_, err := Run(context.Background(), chain, question, WithModel("selected-model"), WithMaxTokens(17), WithTemperature(0.25))
		require.NoError(t, err)
	}
	require.Len(t, requests, 3, "first answer, condensed follow-up, second answer")
	for i := range 3 {
		body := <-requests
		assert.Equal(t, "selected-model", body["model"], "request %d", i)
		assert.Equal(t, float64(17), body["max_completion_tokens"], "request %d", i)
		assert.Equal(t, 0.25, body["temperature"], "request %d", i)
	}
}
