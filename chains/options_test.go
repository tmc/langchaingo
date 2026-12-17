package chains

import (
	"context"
	"testing"

	"github.com/tmc/langchaingo/llms"
)

func TestGetLLMCallOptionsStreamingPresence(t *testing.T) {
	stream := func(context.Context, []byte) error { return nil }

	tests := []struct {
		name    string
		options []ChainCallOption
		want    func(context.Context, []byte) error
	}{
		{name: "absent", want: stream},
		{name: "explicit nil", options: []ChainCallOption{WithStreamingFunc(nil)}},
		{name: "explicit function", options: []ChainCallOption{WithStreamingFunc(stream)}, want: stream},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts := llms.CallOptions{StreamingFunc: stream}
			for _, option := range GetLLMCallOptions(test.options...) {
				option(&opts)
			}
			if opts.StreamingFunc == nil && test.want != nil {
				t.Fatal("streaming function was cleared")
			}
			if opts.StreamingFunc != nil && test.want == nil {
				t.Fatal("streaming function was not cleared")
			}
		})
	}
}

func TestGetLLMCallOptionsThinking(t *testing.T) {
	config := &llms.ThinkingConfig{Effort: llms.ThinkingEffortNone}

	tests := []struct {
		name    string
		options []ChainCallOption
		want    *llms.ThinkingConfig
	}{
		{name: "absent", want: nil},
		{name: "explicit nil", options: []ChainCallOption{WithThinking(nil)}, want: nil},
		{name: "with config", options: []ChainCallOption{WithThinking(config)}, want: config},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var opts llms.CallOptions
			for _, option := range GetLLMCallOptions(test.options...) {
				option(&opts)
			}
			stored := llms.GetThinkingConfig(&opts)
			if stored != test.want {
				t.Fatalf("thinking config: got %v, want %v", stored, test.want)
			}
		})
	}
}
