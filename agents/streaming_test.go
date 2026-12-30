package agents_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/fake"
)

type streamRecorder struct {
	callbacks.SimpleHandler
	chunks []string
}

func (r *streamRecorder) HandleStreamingFunc(_ context.Context, chunk []byte) {
	r.chunks = append(r.chunks, string(chunk))
}

type modelWithDefaultStream struct {
	llms.Model
	chunks []string
}

func (m *modelWithDefaultStream) GenerateContent(
	ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption,
) (*llms.ContentResponse, error) {
	stream := llms.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
		m.chunks = append(m.chunks, string(chunk))
		return nil
	})
	return m.Model.GenerateContent(ctx, messages, append([]llms.CallOption{stream}, options...)...)
}

func TestAgentStreamingOptions(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		response string
		newAgent func(llms.Model, ...agents.Option) agents.Agent
	}{
		{"conversational", "AI:42", func(m llms.Model, opts ...agents.Option) agents.Agent {
			return agents.NewConversationalAgent(m, nil, opts...)
		}},
		{"one shot", "Final Answer:42", func(m llms.Model, opts ...agents.Option) agents.Agent {
			return agents.NewOneShotAgent(m, nil, opts...)
		}},
		{"OpenAI functions", "42", func(m llms.Model, opts ...agents.Option) agents.Agent {
			return agents.NewOpenAIFunctionsAgent(m, nil, opts...)
		}},
	} {
		run := func(t *testing.T, e *agents.Executor, options ...chains.ChainCallOption) {
			t.Helper()
			answer, err := chains.Run(t.Context(), e, "6*7", options...)
			require.NoError(t, err)
			require.Equal(t, "42", answer)
		}
		t.Run(tt.name+"/model default", func(t *testing.T) {
			model := &modelWithDefaultStream{Model: fake.NewFakeLLM([]string{tt.response})}
			executor := agents.NewExecutor(tt.newAgent(model))
			run(t, executor)
			require.Equal(t, []string{tt.response}, model.chunks)

			var handler streamRecorder
			run(t, executor, chains.WithCallback(&handler))
			require.Equal(t, []string{tt.response}, handler.chunks)
			run(t, executor, chains.WithCallback(&handler), chains.WithStreamingFunc(nil))
			require.Len(t, handler.chunks, 1)
			require.Len(t, model.chunks, 1)
		})
		t.Run(tt.name+"/explicit stream", func(t *testing.T) {
			var fallback, override streamRecorder
			model := fake.NewFakeLLM([]string{tt.response})
			executor := agents.NewExecutor(tt.newAgent(model, agents.WithCallbacksHandler(&fallback)))
			stop := errors.New("stop streaming")
			stream := chains.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
				require.Equal(t, tt.response, string(chunk))
				return stop
			})
			callback := chains.WithCallback(&override)
			for _, options := range [][]chains.ChainCallOption{{stream, callback}, {callback, stream}} {
				_, err := chains.Run(t.Context(), executor, "6*7", options...)
				require.ErrorIs(t, err, stop)
			}
			require.Empty(t, fallback.chunks)
			require.Empty(t, override.chunks)
		})
		t.Run(tt.name+"/agent default", func(t *testing.T) {
			model := fake.NewFakeLLM([]string{tt.response})
			var fallback streamRecorder
			agent := tt.newAgent(model, agents.WithCallbacksHandler(&fallback))
			executor := agents.NewExecutor(agent)
			run(t, executor, chains.WithStreamingFunc(nil))
			run(t, executor, chains.WithCallback(nil))
			require.Empty(t, fallback.chunks)

			var override streamRecorder
			run(t, executor, chains.WithCallback(&override))
			require.Equal(t, []string{tt.response}, override.chunks)
			require.Empty(t, fallback.chunks)

			run(t, executor)
			require.Equal(t, []string{tt.response}, fallback.chunks)
		})
	}
}
