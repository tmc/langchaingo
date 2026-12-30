package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tmc/langchaingo/llms"
)

type orderedCallbackRecorder struct {
	callbackRecorder
	mu     sync.Mutex
	events []string
}

func (r *orderedCallbackRecorder) record(event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func (r *orderedCallbackRecorder) HandleLLMGenerateContentStart(ctx context.Context, ms []llms.MessageContent) {
	r.callbackRecorder.HandleLLMGenerateContentStart(ctx, ms)
	r.record("llm_start")
}

func (r *orderedCallbackRecorder) HandleLLMGenerateContentEnd(ctx context.Context, res *llms.ContentResponse) {
	r.callbackRecorder.HandleLLMGenerateContentEnd(ctx, res)
	r.record("llm_end")
}

func (r *orderedCallbackRecorder) HandleLLMError(ctx context.Context, err error) {
	r.callbackRecorder.HandleLLMError(ctx, err)
	r.record("llm_error")
}

func writeSSEEvents(w http.ResponseWriter, events []string) {
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	for _, e := range events {
		_, _ = io.WriteString(w, "data: "+e+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}
}

var (
	roundTripTurn1Events = []string{
		`{"type":"message_start","message":{"id":"msg_turn1","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":100,"cache_creation_input_tokens":20,"cache_read_input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Need weather "}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"for Paris."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"EqQBCgIYAhIM"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"1gbcDa9GJwZA2b3h"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"encrypted_blob_xyz"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Checking "}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Paris."}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"\"Paris\"}"}}`,
		`{"type":"content_block_stop","index":3}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":42}}`,
		`{"type":"message_stop"}`,
	}
	roundTripTurn2Events = []string{
		`{"type":"message_start","message":{"id":"msg_turn2","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":180,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Got 18C sunny."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"SecondTurnSignatureXYZ789"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"It is 18C and sunny in Paris."}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":15}}`,
		`{"type":"message_stop"}`,
	}
)

func newSignatureRoundTripServer(t *testing.T, wantTurn1Sig string) *httptest.Server {
	t.Helper()
	var (
		mu       sync.Mutex
		requests int
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests++
		turn := requests
		mu.Unlock()

		if turn == 1 {
			writeSSEEvents(w, roundTripTurn1Events)
			return
		}
		// Enforce Anthropic's API rule on turn 2: assistant thinking blocks
		// must carry their original signature verbatim.
		if err := verifyTurn2AssistantThinking(body, wantTurn1Sig); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":{"type":"invalid_request_error","message":%q}}`, err.Error())
			return
		}
		writeSSEEvents(w, roundTripTurn2Events)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestGenerateContentStreamingThinkingSignatureRoundTrip(t *testing.T) {
	const (
		turn1Sig = "EqQBCgIYAhIM1gbcDa9GJwZA2b3h"
		turn2Sig = "SecondTurnSignatureXYZ789"
	)

	server := newSignatureRoundTripServer(t, turn1Sig)
	rec := &orderedCallbackRecorder{}
	llm, err := New(
		WithToken("test-token"),
		WithModel("claude-sonnet-4-6"),
		WithBaseURL(server.URL),
		WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	llm.CallbacksHandler = rec

	msgs := []llms.MessageContent{
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: "Weather in Paris?"}}},
	}
	streamOpts := []llms.CallOption{
		llms.WithThinkingMode(llms.ThinkingModeMedium),
		llms.WithStreamingReasoningFunc(func(_ context.Context, reasoning, chunk []byte) error {
			rec.record("reasoning_cb:" + string(reasoning) + "|" + string(chunk))
			return nil
		}),
		llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
			rec.record("text:" + string(chunk))
			return nil
		}),
	}

	resp1, err := llm.GenerateContent(context.Background(), msgs, streamOpts...)
	require.NoError(t, err)
	require.Len(t, resp1.Choices, 4)

	thinkingPart, ok := resp1.Choices[0].Parts[0].(llms.ThinkingContent)
	require.True(t, ok)
	assert.Equal(t, "Need weather for Paris.", thinkingPart.Thinking)
	assert.Equal(t, turn1Sig, thinkingPart.Signature)
	assert.Equal(t, turn1Sig, resp1.Choices[0].GenerationInfo["ThinkingSignature"])
	assert.Equal(t, "tool_use", resp1.Choices[0].StopReason)
	assert.Equal(t, 100, resp1.Choices[0].GenerationInfo["InputTokens"])
	assert.Equal(t, 42, resp1.Choices[0].GenerationInfo["OutputTokens"])

	redactedPart, ok := resp1.Choices[1].Parts[0].(llms.RedactedThinkingContent)
	require.True(t, ok)
	assert.Equal(t, "encrypted_blob_xyz", redactedPart.Data)

	assert.Equal(t, []string{
		"llm_start",
		"reasoning_cb:Need weather |",
		"reasoning_cb:for Paris.|",
		"text:Checking ",
		"reasoning_cb:|Checking ",
		"text:Paris.",
		"reasoning_cb:|Paris.",
		"llm_end",
	}, rec.events)
	assert.Same(t, resp1, rec.lastEnd)

	// Replay every choice's parts in order alongside the tool result.
	var aiParts []llms.ContentPart
	for _, c := range resp1.Choices {
		aiParts = append(aiParts, c.Parts...)
	}
	msgs = append(msgs,
		llms.MessageContent{Role: llms.ChatMessageTypeAI, Parts: aiParts},
		llms.MessageContent{
			Role: llms.ChatMessageTypeTool,
			Parts: []llms.ContentPart{
				llms.ToolCallResponse{ToolCallID: "toolu_1", Name: "get_weather", Content: "18C sunny"},
			},
		},
	)

	resp2, err := llm.GenerateContent(context.Background(), msgs, streamOpts...)
	require.NoError(t, err)
	require.Len(t, resp2.Choices, 2)
	t2, ok := resp2.Choices[0].Parts[0].(llms.ThinkingContent)
	require.True(t, ok)
	assert.Equal(t, turn2Sig, t2.Signature)
	assert.Equal(t, "It is 18C and sunny in Paris.", resp2.Choices[1].Content)
}

func verifyTurn2AssistantThinking(body map[string]any, wantSig string) error {
	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 3 {
		return fmt.Errorf("expected 3 messages, got %d", len(messages))
	}
	assistantMsg, ok := messages[1].(map[string]any)
	if !ok || assistantMsg["role"] != RoleAssistant {
		return fmt.Errorf("messages[1] is not assistant")
	}
	blocks, ok := assistantMsg["content"].([]any)
	if !ok || len(blocks) != 4 {
		return fmt.Errorf("expected 4 assistant content blocks, got %d", len(blocks))
	}
	thinking, ok := blocks[0].(map[string]any)
	if !ok || thinking["type"] != "thinking" {
		return fmt.Errorf("blocks[0] is not thinking")
	}
	gotSig, _ := thinking["signature"].(string)
	if gotSig != wantSig {
		return fmt.Errorf("thinking block signature = %q, want %q", gotSig, wantSig)
	}
	redacted, ok := blocks[1].(map[string]any)
	if !ok || redacted["type"] != "redacted_thinking" || redacted["data"] != "encrypted_blob_xyz" {
		return fmt.Errorf("blocks[1] redacted_thinking mismatch: %v", redacted)
	}
	return nil
}

func TestGenerateContentStreamingMatchesNonStreaming(t *testing.T) {
	nonStreamBody := `{
		"id": "msg_parity",
		"type": "message",
		"role": "assistant",
		"model": "claude-sonnet-4-6",
		"content": [
			{"type": "thinking", "thinking": "Checking parity.", "signature": "sig_parity_123"},
			{"type": "redacted_thinking", "data": "opaque_parity"},
			{"type": "text", "text": "Calling tool."},
			{"type": "tool_use", "id": "toolu_p", "name": "lookup", "input": {"k": "v"}}
		],
		"stop_reason": "tool_use",
		"stop_sequence": null,
		"usage": {"input_tokens": 30, "output_tokens": 12, "cache_creation_input_tokens": 5, "cache_read_input_tokens": 3}
	}`
	streamEvents := []string{
		`{"type":"message_start","message":{"id":"msg_parity","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":30,"cache_creation_input_tokens":5,"cache_read_input_tokens":3,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Checking parity."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_parity_123"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"opaque_parity"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Calling tool."}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_p","name":"lookup","input":{}}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"k\":\"v\"}"}}`,
		`{"type":"content_block_stop","index":3}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":12}}`,
		`{"type":"message_stop"}`,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stream bool `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if body.Stream {
			writeSSEEvents(w, streamEvents)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, nonStreamBody)
	}))
	t.Cleanup(server.Close)

	llm, err := New(WithToken("test-token"), WithModel("claude-sonnet-4-6"), WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	require.NoError(t, err)
	msgs := []llms.MessageContent{
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: "hi"}}},
	}

	nonStreamResp, err := llm.GenerateContent(context.Background(), msgs)
	require.NoError(t, err)

	streamResp, err := llm.GenerateContent(
		context.Background(),
		msgs,
		llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }),
		llms.WithStreamingReasoningFunc(func(context.Context, []byte, []byte) error { return nil }),
	)
	require.NoError(t, err)
	assert.Equal(t, nonStreamResp, streamResp)
}

func TestGenerateContentStreamingContextCancellation(t *testing.T) {
	t.Run("cancel mid-stream before signature_delta", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeSSEEvents(w, []string{
				`{"type":"message_start","message":{"id":"m_cancel","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"partial"}}`,
			})
			<-r.Context().Done()
		}))
		t.Cleanup(server.Close)

		rec := &orderedCallbackRecorder{}
		llm, err := New(WithToken("test-token"), WithModel("claude-sonnet-4-6"), WithBaseURL(server.URL), WithHTTPClient(server.Client()))
		require.NoError(t, err)
		llm.CallbacksHandler = rec

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		_, err = llm.GenerateContent(ctx, []llms.MessageContent{
			{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: "hi"}}},
		}, llms.WithStreamingReasoningFunc(func(_ context.Context, _, _ []byte) error {
			cancel()
			return nil
		}))
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, rec.starts)
		assert.Equal(t, 1, rec.errors)
		assert.Equal(t, 0, rec.ends)
	})

	t.Run("callback error aborts stream", func(t *testing.T) {
		sentinel := errors.New("stop streaming")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeSSEEvents(w, []string{
				`{"type":"message_start","message":{"id":"m_err","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"partial"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
				`{"type":"message_stop"}`,
			})
		}))
		t.Cleanup(server.Close)

		rec := &orderedCallbackRecorder{}
		llm, err := New(WithToken("test-token"), WithModel("claude-sonnet-4-6"), WithBaseURL(server.URL), WithHTTPClient(server.Client()))
		require.NoError(t, err)
		llm.CallbacksHandler = rec

		_, err = llm.GenerateContent(context.Background(), []llms.MessageContent{
			{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: "hi"}}},
		}, llms.WithStreamingReasoningFunc(func(_ context.Context, _, _ []byte) error {
			return sentinel
		}))
		require.Error(t, err)
		assert.ErrorIs(t, err, sentinel)
		assert.Equal(t, 1, rec.starts)
		assert.Equal(t, 1, rec.errors)
		assert.Equal(t, 0, rec.ends)
	})
}
