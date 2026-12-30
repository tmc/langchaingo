package anthropicclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// producerFrame appears in the stack of any goroutine running inside
// parseStreamingMessageResponse. It names the function, not one particular
// goroutine, which is all these tests need: no goroutine may still be
// executing there once the call has returned. Counting goroutines instead
// would report a leak cured by any unrelated goroutine exiting at the same
// time. assertProducerFrameCurrent checks that the frame still matches.
const producerFrame = "anthropicclient.parseStreamingMessageResponse.func"

func producerRunning() bool {
	// Grow until the dump fits. runtime.Stack truncates silently at len(buf),
	// and a truncated dump reads as no producer running, turning a real leak
	// into a pass. Around 200 goroutines with deep stacks is enough to cross
	// a fixed 1 MiB buffer.
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return strings.Contains(string(buf[:n]), producerFrame)
		}
		buf = make([]byte, 2*len(buf))
	}
}

// waitForProducerExit waits for every stream producer to stop running. These
// tests must not run in parallel with each other, or with any other test that
// leaves a producer behind.
func waitForProducerExit(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for producerRunning() {
		if time.Now().After(deadline) {
			t.Fatal("stream producer did not exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// assertProducerFrameCurrent runs a producer and requires producerFrame to
// appear while it is parked and to go once it returns. It guards producerFrame
// against the producer being renamed or moved out of
// parseStreamingMessageResponse, which would silently turn a leak check into
// one that passes whatever the producer does. Callers run it before the code
// they are checking, so a producer leaked by that code can never satisfy it.
func assertProducerFrameCurrent(t *testing.T) {
	t.Helper()
	// Wait rather than fail outright. parseStreamingMessageResponse returns as
	// soon as the producer closes the event channel, so a producer that
	// finished normally in an earlier test can still be popping its deferred
	// frame here. That clears at once; a producer wedged by the defect this
	// file tests never does, so waiting costs nothing and drops a false
	// failure.
	deadline := time.Now().Add(2 * time.Second)
	for producerRunning() {
		if time.Now().After(deadline) {
			t.Fatal("a stream producer was already running before this test")
		}
		time.Sleep(10 * time.Millisecond)
	}

	pr, pw := io.Pipe()
	// Unpark the producer however this function ends. Without it a failure
	// below would leave the producer blocked for the rest of the run.
	defer pw.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		//nolint:errcheck // The partial event below ends the stream; the error is the point.
		parseStreamingMessageResponse(context.Background(), &http.Response{Body: pr}, &messagePayload{})
	}()

	// An unterminated line parks the producer in its read.
	if _, err := io.WriteString(pw, "data: "); err != nil {
		t.Fatalf("writing to the stream: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for !producerRunning() {
		if time.Now().After(deadline) {
			t.Fatalf("no goroutine stack contains %q while a producer is running", producerFrame)
		}
		time.Sleep(10 * time.Millisecond)
	}

	pw.Close()
	<-done
	deadline = time.Now().Add(2 * time.Second)
	for producerRunning() {
		if time.Now().After(deadline) {
			t.Fatal("the guard's own producer did not exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestParseStreamingMessageResponseStopsAfterProviderError(t *testing.T) {
	assertProducerFrameCurrent(t)

	body := "data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"overloaded\"}}\n\n" +
		"data: {\"type\":\"message_stop\"}\n\n"
	_, err := parseStreamingMessageResponse(context.Background(), &http.Response{Body: io.NopCloser(strings.NewReader(body))}, &messagePayload{})
	if err == nil {
		t.Fatal("parseStreamingMessageResponse returned nil error")
	}
	// The consumer returns on the first error. A producer that keeps
	// reading blocks forever on its next send.
	waitForProducerExit(t)
}

func TestParseStreamingMessageResponseTextDeltaCallbackErrorStopsProducer(t *testing.T) {
	assertProducerFrameCurrent(t)

	sse := buildSSEStream([]string{
		`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"claude-test","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"first"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"second"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_stop"}`,
	})
	var seen []string
	_, err := parseStreamingMessageResponse(
		context.Background(),
		&http.Response{Body: io.NopCloser(strings.NewReader(sse))},
		&messagePayload{
			StreamingReasoningFunc: func(_ context.Context, _, chunk []byte) error {
				seen = append(seen, string(chunk))
				return context.Canceled
			},
		},
	)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []string{"first"}, seen)
	waitForProducerExit(t)
}

func TestStreamProducerFrameIsCurrent(t *testing.T) {
	assertProducerFrameCurrent(t)
}

func Test_parseStreamingMessageResponse_withEmptyInput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	response := createSSEResponse(SSEDataWithEmptyInput)
	defer response.Body.Close()
	payload := &messagePayload{}

	result, err := parseStreamingMessageResponse(ctx, response, payload)

	// Verify results
	require.NoError(t, err, "Parsing should complete without errors")
	require.NotNil(t, result, "Result should not be nil")

	// Additional assertions could verify specific content parsed from the SSE stream
	require.Equal(t, "msg_01KpsxABJ1CZwpfVuT6XFz7T", result.ID, "Message ID should match expected value")
	require.Equal(t, "claude-3-7-sonnet-latest", result.Model, "Model should match expected value")
	require.Equal(t, "assistant", result.Role, "Role should be 'assistant'")
	require.Len(t, result.Content, 2, "Content should contain two blocks")

	firstContent, ok := result.Content[0].(*TextContent)
	require.True(t, ok, "First content block should be of type TextContent")
	require.Equal(t, "I can help you find your current IP address. Let me retrieve that information for you.", firstContent.Text, "First content block text should match expected value")

	secondContent, ok := result.Content[1].(*ToolUseContent)
	require.True(t, ok, "Second content block should be of type ToolUseContent")
	require.Equal(t, "get_current_ip_address", secondContent.Name, "Tool use name should match expected value")
	require.Empty(t, secondContent.Input, "Tool use input should be empty")
}

func TestCreateMessageReasoningOnlyUsesStreamDecoder(t *testing.T) {
	events := []string{
		`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"claude-test","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"consider"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"answer"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_stop"}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}))
	defer server.Close()
	client, err := New("test-key", "claude-test", server.URL)
	require.NoError(t, err)

	var chunks [][2]string
	resp, err := client.createMessage(context.Background(), &messagePayload{
		Model: "claude-test",
		StreamingReasoningFunc: func(_ context.Context, reasoningChunk, chunk []byte) error {
			chunks = append(chunks, [2]string{string(reasoningChunk), string(chunk)})
			return nil
		},
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, [][2]string{{"consider", ""}, {"", "answer"}}, chunks)
	require.Len(t, resp.Content, 2)
	thinking, ok := resp.Content[0].(*ThinkingContent)
	require.True(t, ok, "content[0] is %T", resp.Content[0])
	assert.Equal(t, "consider", thinking.Thinking)
	text, ok := resp.Content[1].(*TextContent)
	require.True(t, ok, "content[1] is %T", resp.Content[1])
	assert.Equal(t, "answer", text.Text)
}

func TestHandleTextDeltaReasoningCallbackError(t *testing.T) {
	t.Parallel()
	payload := &messagePayload{
		StreamingReasoningFunc: func(_ context.Context, reasoning, chunk []byte) error {
			assert.Empty(t, reasoning)
			assert.Equal(t, "answer", string(chunk))
			return context.Canceled
		},
	}
	response := MessageResponsePayload{Content: []Content{&TextContent{}}}
	delta := map[string]interface{}{"text": "answer"}
	_, err := handleTextDelta(context.Background(), delta, response, payload, 0)
	require.ErrorIs(t, err, context.Canceled)
}

func Test_parseStreamingMessageResponse_withInputJSONDeltas(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	response := createSSEResponse(SSEDataWithInputJSONDeltas)
	defer response.Body.Close()
	payload := &messagePayload{}

	result, err := parseStreamingMessageResponse(ctx, response, payload)

	// Verify results
	require.NoError(t, err, "Parsing should complete without errors")
	require.NotNil(t, result, "Result should not be nil")

	// Additional assertions could verify specific content parsed from the SSE stream
	require.Equal(t, "msg_01QdDq6hdDLd5v9fndWvs43Z", result.ID, "Message ID should match expected value")
	require.Equal(t, "claude-3-7-sonnet-latest", result.Model, "Model should match expected value")
	require.Equal(t, "assistant", result.Role, "Role should be 'assistant'")
	require.Len(t, result.Content, 2, "Content should contain two blocks")

	firstContent, ok := result.Content[0].(*TextContent)
	require.True(t, ok, "First content block should be of type TextContent")
	require.Equal(t, "I can help you get the current time. Let me check that for you.", firstContent.Text, "First content block text should match expected value")

	secondContent, ok := result.Content[1].(*ToolUseContent)
	require.True(t, ok, "Second content block should be of type ToolUseContent")
	require.Equal(t, "get_current_time", secondContent.Name, "Tool use name should match expected value")
	require.Equal(t, map[string]interface{}{
		"format": "2006-01-02 15:04:05",
	}, secondContent.Input, "Tool use input should match expected value")
}

// createAnthropicSSEResponse creates an HTTP response containing a simulated
// Anthropic API server-sent events (SSE) stream.
func createSSEResponse(data string) *http.Response {
	recorder := httptest.NewRecorder()
	recorder.Header().Set("Content-Type", "application/json")
	recorder.WriteHeader(http.StatusOK)
	if _, err := recorder.WriteString(data); err != nil {
		panic(err)
	}

	return recorder.Result()
}

const SSEDataWithEmptyInput = `event: message_start
data: {"type":"message_start","message":{"id":"msg_01KpsxABJ1CZwpfVuT6XFz7T","type":"message","role":"assistant","model":"claude-3-7-sonnet-latest","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":417,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":2}}        }

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: ping
data: {"type": "ping"}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"I can"}   }

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" help you find your current IP address. Let me retrieve"}   }

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" that information for you."}}

event: content_block_stop
data: {"type":"content_block_stop","index":0        }

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_01Lz8gVHwSEMLBTTDbTqGcia","name":"get_current_ip_address","input":{}}           }

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":""}           }

event: content_block_stop
data: {"type":"content_block_stop","index":1          }

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":59}   }

event: message_stop
data: {"type":"message_stop"            }`

const SSEDataWithInputJSONDeltas = `event: message_start
data: {"type":"message_start","message":{"id":"msg_01QdDq6hdDLd5v9fndWvs43Z","type":"message","role":"assistant","model":"claude-3-7-sonnet-latest","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":463,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":2}}    }

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}        }

event: ping
data: {"type": "ping"}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"I can"}      }

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" help you get the current time. Let"}        }

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" me check that for you."}        }

event: content_block_stop
data: {"type":"content_block_stop","index":0   }

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_01HSrVQU8QDxAsVwuAdbja45","name":"get_current_time","input":{}}             }

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":""}    }

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"for"}      }

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"mat\": \"20"}          }

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"06-01-0"}  }

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"2 15:04:"}          }

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"05\"}"}           }

event: content_block_stop
data: {"type":"content_block_stop","index":1          }

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":83}            }

event: message_stop
data: {"type":"message_stop"           }`

func Test_messagePayload_TemperatureSerialization(t *testing.T) {
	base := messagePayload{
		Model: "claude-fable-5",
		Messages: []ChatMessage{
			{Role: "user", Content: "hi"},
		},
		MaxTokens: 100,
	}

	t.Run("nil temperature is omitted", func(t *testing.T) {
		data, err := json.Marshal(base)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "temperature")
	})

	t.Run("explicit zero temperature is sent", func(t *testing.T) {
		payload := base
		temperature := 0.0
		payload.Temperature = &temperature
		data, err := json.Marshal(payload)
		require.NoError(t, err)
		assert.Contains(t, string(data), `"temperature":0`)
	})

	t.Run("adaptive thinking omits budget_tokens", func(t *testing.T) {
		payload := base
		payload.Thinking = &ThinkingConfig{Type: "adaptive"}
		data, err := json.Marshal(payload)
		require.NoError(t, err)
		assert.Contains(t, string(data), `"thinking":{"type":"adaptive"}`)
		assert.NotContains(t, string(data), "budget_tokens")
	})
}

func Test_messagePayload_SystemSerialization(t *testing.T) {
	base := messagePayload{
		Model: "claude-fable-5",
		Messages: []ChatMessage{
			{Role: "user", Content: "hi"},
		},
		MaxTokens: 100,
	}
	c := &Client{}

	t.Run("empty system is omitted", func(t *testing.T) {
		payload := base
		payload.System = ""
		c.setMessageDefaults(&payload)
		data, err := json.Marshal(payload)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "system")
	})

	t.Run("plain string keeps string encoding", func(t *testing.T) {
		payload := base
		payload.System = "You are helpful"
		c.setMessageDefaults(&payload)
		data, err := json.Marshal(payload)
		require.NoError(t, err)
		assert.Contains(t, string(data), `"system":"You are helpful"`)
	})

	t.Run("blocks with cache control and ttl", func(t *testing.T) {
		payload := base
		payload.System = []TextContent{
			{Type: "text", Text: "Big prefix", CacheControl: &CacheControl{Type: "ephemeral", TTL: "1h"}},
		}
		c.setMessageDefaults(&payload)
		data, err := json.Marshal(payload)
		require.NoError(t, err)
		assert.Contains(t, string(data),
			`"system":[{"type":"text","text":"Big prefix","cache_control":{"type":"ephemeral","ttl":"1h"}}]`)
	})
}

func Test_parseStreamingMessageResponse_keepsThinkingSignature(t *testing.T) {
	t.Parallel()
	events := []string{
		`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"claude-test","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Need the weather."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"EqQBCgIYAhIM1gbcDa9GJwZA2b3h"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"city\":\"Paris\"}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":20}}`,
		`{"type":"message_stop"}`,
	}
	var sb strings.Builder
	for _, e := range events {
		sb.WriteString("data: " + e + "\n\n")
	}
	response := createSSEResponse(sb.String())
	defer response.Body.Close()

	result, err := parseStreamingMessageResponse(context.Background(), response, &messagePayload{})
	require.NoError(t, err)
	require.Len(t, result.Content, 2)

	thinking, ok := result.Content[0].(*ThinkingContent)
	require.True(t, ok, "content[0] is %T", result.Content[0])
	assert.Equal(t, "Need the weather.", thinking.Thinking)
	// The signature must be sent back with the thinking block when the tool
	// result is returned, otherwise the API rejects the follow-up request.
	assert.Equal(t, "EqQBCgIYAhIM1gbcDa9GJwZA2b3h", thinking.Signature)

	toolUse, ok := result.Content[1].(*ToolUseContent)
	require.True(t, ok, "content[1] is %T", result.Content[1])
	assert.Equal(t, map[string]any{"city": "Paris"}, toolUse.Input)
}

func buildSSEStream(events []string) string {
	var sb strings.Builder
	for _, e := range events {
		sb.WriteString("data: " + e + "\n\n")
	}
	return sb.String()
}

func Test_parseStreamingMessageResponse_thinkingSignatureCases(t *testing.T) {
	t.Parallel()

	t.Run("chunked signature does not invoke stream callbacks", func(t *testing.T) {
		t.Parallel()
		sse := buildSSEStream([]string{
			`{"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","content":[],"model":"claude-test","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Step 1. "}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Step 2."}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_part_1_"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_part_2"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Done."}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":12}}`,
			`{"type":"message_stop"}`,
		})
		resp := createSSEResponse(sse)
		defer resp.Body.Close()

		var reasoningEvents [][2]string
		var textChunks []string
		payload := &messagePayload{
			StreamingReasoningFunc: func(_ context.Context, r, chunk []byte) error {
				reasoningEvents = append(reasoningEvents, [2]string{string(r), string(chunk)})
				return nil
			},
			StreamingFunc: func(_ context.Context, chunk []byte) error {
				textChunks = append(textChunks, string(chunk))
				return nil
			},
		}

		result, err := parseStreamingMessageResponse(context.Background(), resp, payload)
		require.NoError(t, err)
		require.Len(t, result.Content, 2)
		thinking, ok := result.Content[0].(*ThinkingContent)
		require.True(t, ok)
		assert.Equal(t, "Step 1. Step 2.", thinking.Thinking)
		assert.Equal(t, "sig_part_1_sig_part_2", thinking.Signature)
		assert.Equal(t, [][2]string{{"Step 1. ", ""}, {"Step 2.", ""}, {"", "Done."}}, reasoningEvents)
		assert.Equal(t, []string{"Done."}, textChunks)
	})

	t.Run("omitted thinking text keeps signature", func(t *testing.T) {
		t.Parallel()
		sse := buildSSEStream([]string{
			`{"type":"message_start","message":{"id":"m2","type":"message","role":"assistant","content":[],"model":"claude-fable-5","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"omitted_sig_abc"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Answer"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		})
		resp := createSSEResponse(sse)
		defer resp.Body.Close()

		var reasoningEvents [][2]string
		result, err := parseStreamingMessageResponse(context.Background(), resp, &messagePayload{
			StreamingReasoningFunc: func(_ context.Context, r, chunk []byte) error {
				reasoningEvents = append(reasoningEvents, [2]string{string(r), string(chunk)})
				return nil
			},
		})
		require.NoError(t, err)
		require.Len(t, result.Content, 2)
		thinking, ok := result.Content[0].(*ThinkingContent)
		require.True(t, ok)
		assert.Empty(t, thinking.Thinking)
		assert.Equal(t, "omitted_sig_abc", thinking.Signature)
		assert.Equal(t, [][2]string{{"", "Answer"}}, reasoningEvents)
	})

	t.Run("multiple thinking and redacted blocks keep distinct signatures", func(t *testing.T) {
		t.Parallel()
		sse := buildSSEStream([]string{
			`{"type":"message_start","message":{"id":"m3","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":8,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"First thought"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_first"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"encrypted_mid"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"thinking_delta","thinking":"Second thought"}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"signature_delta","signature":"sig_second"}}`,
			`{"type":"content_block_stop","index":2}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":15}}`,
			`{"type":"message_stop"}`,
		})
		resp := createSSEResponse(sse)
		defer resp.Body.Close()

		result, err := parseStreamingMessageResponse(context.Background(), resp, &messagePayload{})
		require.NoError(t, err)
		require.Len(t, result.Content, 3)

		t0, ok := result.Content[0].(*ThinkingContent)
		require.True(t, ok)
		assert.Equal(t, "First thought", t0.Thinking)
		assert.Equal(t, "sig_first", t0.Signature)

		r1, ok := result.Content[1].(*RedactedThinkingContent)
		require.True(t, ok)
		assert.Equal(t, "encrypted_mid", r1.Data)

		t2, ok := result.Content[2].(*ThinkingContent)
		require.True(t, ok)
		assert.Equal(t, "Second thought", t2.Thinking)
		assert.Equal(t, "sig_second", t2.Signature)
	})

	t.Run("empty signature delta is accepted", func(t *testing.T) {
		t.Parallel()
		sse := buildSSEStream([]string{
			`{"type":"message_start","message":{"id":"m4","type":"message","role":"assistant","content":[],"model":"claude-test","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":""}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_stop"}`,
		})
		resp := createSSEResponse(sse)
		defer resp.Body.Close()

		result, err := parseStreamingMessageResponse(context.Background(), resp, &messagePayload{})
		require.NoError(t, err)
		require.Len(t, result.Content, 1)
		thinking, ok := result.Content[0].(*ThinkingContent)
		require.True(t, ok)
		assert.Empty(t, thinking.Signature)
	})
}

func Test_parseStreamingMessageResponse_signatureDeltaErrors(t *testing.T) {
	assertProducerFrameCurrent(t)

	msgStart := `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"claude-test","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`
	tests := []struct {
		name        string
		events      []string
		wantErr     error
		wantContain string
	}{
		{
			name: "missing signature field",
			events: []string{
				msgStart,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta"}}`,
				`{"type":"message_stop"}`,
			},
			wantErr: ErrInvalidDeltaSignatureField,
		},
		{
			name: "non-string signature field",
			events: []string{
				msgStart,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":123}}`,
				`{"type":"message_stop"}`,
			},
			wantErr: ErrInvalidDeltaSignatureField,
		},
		{
			name: "signature delta on text block",
			events: []string{
				msgStart,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
				`{"type":"message_stop"}`,
			},
			wantContain: "failed to cast to ThinkingContent at index 0",
		},
		{
			name: "signature delta on redacted thinking block",
			events: []string{
				msgStart,
				`{"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"opaque"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
				`{"type":"message_stop"}`,
			},
			wantContain: "failed to cast to ThinkingContent at index 0",
		},
		{
			name: "out of range index",
			events: []string{
				msgStart,
				`{"type":"content_block_delta","index":2,"delta":{"type":"signature_delta","signature":"sig"}}`,
				`{"type":"message_stop"}`,
			},
			wantErr: ErrContentIndexOutOfRange,
		},
		{
			name: "negative index",
			events: []string{
				msgStart,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":-1,"delta":{"type":"signature_delta","signature":"sig"}}`,
				`{"type":"message_stop"}`,
			},
			wantErr: ErrContentIndexOutOfRange,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := createSSEResponse(buildSSEStream(tt.events))
			defer resp.Body.Close()

			_, err := parseStreamingMessageResponse(context.Background(), resp, &messagePayload{})
			require.Error(t, err)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			}
			if tt.wantContain != "" {
				assert.ErrorContains(t, err, tt.wantContain)
			}
			waitForProducerExit(t)
		})
	}
}

func BenchmarkParseStreamingMessageResponseThinkingSignature(b *testing.B) {
	sse := buildSSEStream([]string{
		`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":100,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Need the weather in Paris."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"EqQBCgIYAhIM1gbcDa9GJwZA2b3h"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"city\":\"Paris\"}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":20}}`,
		`{"type":"message_stop"}`,
	})
	payload := &messagePayload{}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(sse))}
		res, err := parseStreamingMessageResponse(ctx, resp, payload)
		if err != nil {
			b.Fatal(err)
		}
		if len(res.Content) != 2 {
			b.Fatalf("unexpected content length: %d", len(res.Content))
		}
	}
}
