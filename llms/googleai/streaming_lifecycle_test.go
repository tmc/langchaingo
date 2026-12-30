package googleai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/llms"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type recordingCallbacks struct {
	callbacks.SimpleHandler
	events  []string
	endResp *llms.ContentResponse
}

func (r *recordingCallbacks) HandleLLMGenerateContentStart(_ context.Context, _ []llms.MessageContent) {
	r.events = append(r.events, "start")
}

func (r *recordingCallbacks) HandleLLMGenerateContentEnd(_ context.Context, res *llms.ContentResponse) {
	r.events = append(r.events, "end")
	r.endResp = res
}

type scriptedReader struct {
	reads []func() ([]byte, error)
	idx   int
}

func (s *scriptedReader) Read(p []byte) (int, error) {
	if s.idx >= len(s.reads) {
		return 0, io.EOF
	}
	data, err := s.reads[s.idx]()
	s.idx++
	n := copy(p, data)
	return n, err
}

func (s *scriptedReader) Close() error { return nil }

func newTestModel(t *testing.T, rt roundTripFunc) *GoogleAI {
	t.Helper()
	client := &http.Client{Transport: rt}
	model, err := New(context.Background(), WithRest(), WithAPIKey("test-key"), WithHTTPClient(client))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = model.Close() })
	return model
}

func jsonStreamResponse(body io.ReadCloser) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       body,
	}
}

func TestStreamingCallbackError(t *testing.T) {
	wantErr := errors.New("stop streaming")
	model := newTestModel(t, func(*http.Request) (*http.Response, error) {
		return jsonStreamResponse(io.NopCloser(strings.NewReader(`[
			{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}]},
			{"candidates":[{"content":{"parts":[{"text":"two"}],"role":"model"},"finishReason":1}]}
		]`))), nil
	})

	response, err := model.GenerateContent(context.Background(), []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
	}, llms.WithStreamingFunc(func(context.Context, []byte) error {
		return wantErr
	}))
	if !errors.Is(err, wantErr) {
		t.Fatalf("GenerateContent error = %v, want %v", err, wantErr)
	}
	if response != nil {
		t.Fatalf("GenerateContent response = %#v, want nil", response)
	}
}

type finalChunkCase struct {
	name       string
	chunks     []string
	messages   []llms.MessageContent
	streaming  bool
	wantChunks []string
	wantText   string
	wantStop   string
	wantInput  int32
	wantOutput int32
	wantTotal  int32
}

func finalChunkCases() []finalChunkCase {
	const (
		first = `{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":1,"totalTokenCount":5}}`
		middle = `{"candidates":[{"content":{"parts":[{"text":" mid"}],"role":"model"}}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":20,"totalTokenCount":24}}`
		stop = `{"candidates":[{"content":{"parts":[{"text":" two"}],"role":"model"},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":57,"totalTokenCount":61}}`
		noContent = `{"candidates":[{"finishReason":"MAX_TOKENS"}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":100,"totalTokenCount":104}}`
		noUsage   = `{"candidates":[{"content":{"parts":[{"text":" two"}],"role":"model"},"finishReason":"STOP"}]}`
		onlyUsage = `{"candidates":[{}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":58,"totalTokenCount":62}}`
		onlyUsageAfterMax = `{"candidates":[{}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":105,"totalTokenCount":109}}`
		usageNoCandidates = `{"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":59,"totalTokenCount":63}}`
	)
	human := llms.TextParts(llms.ChatMessageTypeHuman, "hello")
	ai := llms.TextParts(llms.ChatMessageTypeAI, "hi there")
	system := llms.TextParts(llms.ChatMessageTypeSystem, "be brief")

	return []finalChunkCase{
		{"streaming", []string{first, stop}, []llms.MessageContent{human}, true, []string{"one", " two"}, "one two", "FinishReasonStop", 4, 57, 61},
		{"streaming multi-chunk accumulation", []string{first, middle, stop}, []llms.MessageContent{human}, true, []string{"one", " mid", " two"}, "one mid two", "FinishReasonStop", 4, 57, 61},
		{"streaming with system message", []string{first, stop}, []llms.MessageContent{system, human}, true, []string{"one", " two"}, "one two", "FinishReasonStop", 4, 57, 61},
		{"streaming, last chunk without content", []string{first, noContent}, []llms.MessageContent{human}, true, []string{"one"}, "one", "FinishReasonMaxTokens", 4, 100, 104},
		{"streaming, last chunk without usage", []string{first, noUsage}, []llms.MessageContent{human}, true, []string{"one", " two"}, "one two", "FinishReasonStop", 4, 1, 5},
		{"streaming, last chunk with only usage", []string{first, stop, onlyUsage}, []llms.MessageContent{human}, true, []string{"one", " two"}, "one two", "FinishReasonStop", 4, 58, 62},
		{"streaming, contentless finish then usage only", []string{first, noContent, onlyUsageAfterMax}, []llms.MessageContent{human}, true, []string{"one"}, "one", "FinishReasonMaxTokens", 4, 105, 109},
		{"streaming, trailing usage without candidates", []string{first, stop, usageNoCandidates}, []llms.MessageContent{human}, true, []string{"one", " two"}, "one two", "FinishReasonStop", 4, 59, 63},
		// Without a StreamingFunc, a request with a system message or history
		// still reads the reply from a stream.
		{"system message", []string{first, stop}, []llms.MessageContent{system, human}, false, nil, "one two", "FinishReasonStop", 4, 57, 61},
		{"system message, last chunk without content", []string{first, noContent}, []llms.MessageContent{system, human}, false, nil, "one", "FinishReasonMaxTokens", 4, 100, 104},
		{"system message, last chunk with only usage", []string{first, stop, onlyUsage}, []llms.MessageContent{system, human}, false, nil, "one two", "FinishReasonStop", 4, 58, 62},
		{"history, multi-chunk usage", []string{first, middle, stop}, []llms.MessageContent{human, ai, human}, false, nil, "one mid two", "FinishReasonStop", 4, 57, 61},
	}
}

// Gemini repeats usageMetadata in every chunk with the totals so far, and can
// send the finish reason in a last chunk that has no content.
func TestStreamedResponseFinalChunk(t *testing.T) {
	t.Parallel()
	for _, tt := range finalChunkCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			model := newTestModel(t, func(*http.Request) (*http.Response, error) {
				body := "[" + strings.Join(tt.chunks, ",") + "]"
				return jsonStreamResponse(io.NopCloser(strings.NewReader(body))), nil
			})

			var gotChunks []string
			var opts []llms.CallOption
			if tt.streaming {
				opts = append(opts, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
					gotChunks = append(gotChunks, string(chunk))
					return nil
				}))
			}

			response, err := model.GenerateContent(context.Background(), tt.messages, opts...)
			if err != nil {
				t.Fatal(err)
			}
			if tt.streaming && !reflect.DeepEqual(gotChunks, tt.wantChunks) {
				t.Errorf("streamed chunks = %q, want %q", gotChunks, tt.wantChunks)
			}
			assertChoiceUsageAndStop(t, response.Choices[0], tt)
		})
	}
}

func assertChoiceUsageAndStop(t *testing.T, choice *llms.ContentChoice, tt finalChunkCase) {
	t.Helper()
	if choice.Content != tt.wantText {
		t.Errorf("Content = %q, want %q", choice.Content, tt.wantText)
	}
	if choice.StopReason != tt.wantStop {
		t.Errorf("StopReason = %q, want %q", choice.StopReason, tt.wantStop)
	}
	for key, want := range map[string]int32{
		"input_tokens":     tt.wantInput,
		"PromptTokens":     tt.wantInput,
		"output_tokens":    tt.wantOutput,
		"CompletionTokens": tt.wantOutput,
		"total_tokens":     tt.wantTotal,
		"TotalTokens":      tt.wantTotal,
	} {
		if got := choice.GenerationInfo[key]; got != want {
			t.Errorf("%s = %v, want %d", key, got, want)
		}
	}
}

func TestStreamingCallbackOrdering(t *testing.T) {
	t.Parallel()
	const body = `[
		{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":1,"totalTokenCount":5}},
		{"candidates":[{"content":{"parts":[{"text":" two"}],"role":"model"}}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":9,"totalTokenCount":13}},
		{"candidates":[{"finishReason":"MAX_TOKENS"}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":42,"totalTokenCount":46}}
	]`
	model := newTestModel(t, func(*http.Request) (*http.Response, error) {
		return jsonStreamResponse(io.NopCloser(strings.NewReader(body))), nil
	})
	cb := &recordingCallbacks{}
	model.CallbacksHandler = cb

	resp, err := model.GenerateContent(context.Background(), []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
	}, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
		cb.events = append(cb.events, "chunk:"+string(chunk))
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	wantEvents := []string{"start", "chunk:one", "chunk: two", "end"}
	if !reflect.DeepEqual(cb.events, wantEvents) {
		t.Errorf("callback order = %q, want %q", cb.events, wantEvents)
	}
	if cb.endResp != resp {
		t.Fatalf("HandleLLMGenerateContentEnd response pointer mismatch")
	}
	choice := cb.endResp.Choices[0]
	if choice.Content != "one two" || choice.StopReason != "FinishReasonMaxTokens" {
		t.Errorf("Content=%q StopReason=%q, want %q / %q", choice.Content, choice.StopReason, "one two", "FinishReasonMaxTokens")
	}
	if got := choice.GenerationInfo["output_tokens"]; got != int32(42) {
		t.Errorf("output_tokens = %v, want 42", got)
	}
}

func TestStreamingContextCancellation(t *testing.T) {
	t.Parallel()

	t.Run("canceled before request", func(t *testing.T) {
		t.Parallel()
		model := newTestModel(t, func(req *http.Request) (*http.Response, error) {
			return nil, req.Context().Err()
		})
		cb := &recordingCallbacks{}
		model.CallbacksHandler = cb

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		resp, err := model.GenerateContent(ctx, []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
		}, llms.WithStreamingFunc(func(context.Context, []byte) error {
			t.Error("streaming func should not be called on canceled context")
			return nil
		}))
		if !errors.Is(err, context.Canceled) || resp != nil {
			t.Fatalf("resp=%#v err=%v, want nil / %v", resp, err, context.Canceled)
		}
		if !reflect.DeepEqual(cb.events, []string{"start"}) {
			t.Errorf("events = %q, want [start]", cb.events)
		}
	})

	t.Run("canceled in streaming callback", func(t *testing.T) {
		t.Parallel()
		model := newTestModel(t, func(*http.Request) (*http.Response, error) {
			return jsonStreamResponse(io.NopCloser(strings.NewReader(`[
				{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}]},
				{"candidates":[{"content":{"parts":[{"text":"two"}],"role":"model"},"finishReason":"STOP"}]}
			]`))), nil
		})
		cb := &recordingCallbacks{}
		model.CallbacksHandler = cb

		ctx, cancel := context.WithCancel(context.Background())
		var seen []string
		resp, err := model.GenerateContent(ctx, []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
		}, llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
			seen = append(seen, string(chunk))
			cancel()
			return ctx.Err()
		}))
		if !errors.Is(err, context.Canceled) || resp != nil {
			t.Fatalf("resp=%#v err=%v, want nil / %v", resp, err, context.Canceled)
		}
		if !reflect.DeepEqual(seen, []string{"one"}) || !reflect.DeepEqual(cb.events, []string{"start"}) {
			t.Errorf("seen=%q events=%q, want [one] / [start]", seen, cb.events)
		}
	})
}

func TestStreamingMidStreamErrors(t *testing.T) {
	t.Parallel()

	t.Run("streaming read error", func(t *testing.T) {
		t.Parallel()
		streamErr := errors.New("stream reset")
		body := &scriptedReader{reads: []func() ([]byte, error){
			func() ([]byte, error) {
				return []byte(`[{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}]},`), nil
			},
			func() ([]byte, error) { return nil, streamErr },
		}}
		model := newTestModel(t, func(*http.Request) (*http.Response, error) {
			return jsonStreamResponse(body), nil
		})
		cb := &recordingCallbacks{}
		model.CallbacksHandler = cb

		resp, err := model.GenerateContent(context.Background(), []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
		}, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
		if !errors.Is(err, streamErr) || resp != nil {
			t.Fatalf("resp=%#v err=%v, want nil / %v", resp, err, streamErr)
		}
		if !reflect.DeepEqual(cb.events, []string{"start"}) {
			t.Errorf("events = %q, want [start]", cb.events)
		}
	})

	t.Run("chat sendMessage read error", func(t *testing.T) {
		t.Parallel()
		streamErr := errors.New("chat stream reset")
		body := &scriptedReader{reads: []func() ([]byte, error){
			func() ([]byte, error) {
				return []byte(`[{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}]},`), nil
			},
			func() ([]byte, error) { return nil, streamErr },
		}}
		model := newTestModel(t, func(*http.Request) (*http.Response, error) {
			return jsonStreamResponse(body), nil
		})
		resp, err := model.GenerateContent(context.Background(), []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeSystem, "be brief"),
			llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
		})
		if !errors.Is(err, streamErr) || resp != nil {
			t.Fatalf("resp=%#v err=%v, want nil / %v", resp, err, streamErr)
		}
	})

	t.Run("no candidates without prior candidate", func(t *testing.T) {
		t.Parallel()
		model := newTestModel(t, func(*http.Request) (*http.Response, error) {
			return jsonStreamResponse(io.NopCloser(strings.NewReader(
				`[{"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":1,"totalTokenCount":5}}]`,
			))), nil
		})
		resp, err := model.GenerateContent(context.Background(), []llms.MessageContent{
			llms.TextParts(llms.ChatMessageTypeHuman, "hello"),
		}, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
		if err == nil || !strings.Contains(err.Error(), "expect single candidate") || resp != nil {
			t.Fatalf("resp=%#v err=%v, want nil / expect single candidate", resp, err)
		}
	})
}

func BenchmarkGenerateContentStreaming(b *testing.B) {
	const body = `[
		{"candidates":[{"content":{"parts":[{"text":"one"}],"role":"model"}}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":1,"totalTokenCount":5}},
		{"candidates":[{"content":{"parts":[{"text":" two"}],"role":"model"}}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":20,"totalTokenCount":24}},
		{"candidates":[{"content":{"parts":[{"text":" three"}],"role":"model"},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":57,"totalTokenCount":61}}
	]`
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonStreamResponse(io.NopCloser(strings.NewReader(body))), nil
	})}
	model, err := New(context.Background(), WithRest(), WithAPIKey("test-key"), WithHTTPClient(client))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = model.Close() })

	messages := []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "hello")}
	streamOpt := llms.WithStreamingFunc(func(context.Context, []byte) error { return nil })

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := model.GenerateContent(context.Background(), messages, streamOpt); err != nil {
			b.Fatal(err)
		}
	}
}
