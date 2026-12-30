package agents_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/fake"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/tools"
)

type executorTool struct {
	name string
	call func(context.Context, string) (string, error)
}

func (t executorTool) Name() string        { return t.name }
func (t executorTool) Description() string { return t.name }
func (t executorTool) Call(ctx context.Context, input string) (string, error) {
	return t.call(ctx, input)
}

// Request both tools in one response, then answer once the agent sends results.
type toolCallModel struct{ llms.Model }

func (m toolCallModel) GenerateContent(
	ctx context.Context, messages []llms.MessageContent, opts ...llms.CallOption,
) (*llms.ContentResponse, error) {
	for _, msg := range messages {
		if msg.Role == llms.ChatMessageTypeTool {
			return m.Model.GenerateContent(ctx, messages, opts...)
		}
	}
	calls := []llms.ToolCall{
		{ID: "call1", FunctionCall: &llms.FunctionCall{Name: "calculator", Arguments: `{"__arg1":"2+2"}`}},
		{ID: "call2", FunctionCall: &llms.FunctionCall{Name: "weather", Arguments: `{"__arg1":"Seattle"}`}},
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{ToolCalls: calls}}}, nil
}

func TestExecutorParallelToolCalls(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		model := toolCallModel{fake.NewFakeLLM([]string{"done"})}
		slow := func(_ context.Context, input string) (string, error) {
			time.Sleep(time.Second)
			return input, nil
		}
		a := agents.NewOpenAIFunctionsAgent(model, []tools.Tool{
			executorTool{"calculator", slow}, executorTool{"weather", slow},
		})
		run := func(opts ...agents.Option) time.Duration {
			t.Helper()
			e := agents.NewExecutor(a, append(opts, agents.WithReturnIntermediateSteps())...)
			start := time.Now()
			out, err := chains.Call(t.Context(), e, map[string]any{"input": "Calculate 2+2 and check the weather in Seattle."})
			require.NoError(t, err)
			require.Equal(t, "done", out["output"])
			steps, ok := out["intermediateSteps"].([]schema.AgentStep)
			require.True(t, ok)
			require.Len(t, steps, 2)
			require.Equal(t, "2+2", steps[0].Observation)
			require.Equal(t, "Seattle", steps[1].Observation)
			return time.Since(start)
		}
		require.Equal(t, 2*time.Second, run())
		require.Equal(t, 2*time.Second, run(agents.WithMaxConcurrentToolCalls(-1)))
		require.Equal(t, 2*time.Second, run(agents.WithMaxConcurrentToolCalls(1)))
		require.Equal(t, time.Second, run(agents.WithMaxConcurrentToolCalls(2)))
	})
}

type actionRecorder struct {
	callbacks.SimpleHandler
	actions []schema.AgentAction
}

func (r *actionRecorder) HandleAgentAction(_ context.Context, action schema.AgentAction) {
	r.actions = append(r.actions, action)
}

func TestExecutorToolConcurrencyLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		lookup := executorTool{"lookup", func(_ context.Context, input string) (string, error) {
			if input == "first" {
				time.Sleep(3 * time.Second)
			} else {
				time.Sleep(2 * time.Second)
			}
			return input, nil
		}}
		actions := []schema.AgentAction{
			{Tool: "lookup", ToolInput: "first", ToolID: "a"},
			{Tool: "LOOKUP", ToolInput: "second\nObservation:", ToolID: "b"},
			{Tool: "missing", ToolID: "c"},
			{Tool: "lookup", ToolInput: "last", ToolID: "d"},
		}
		a := &testAgent{actions: actions, tools: []tools.Tool{lookup}}
		recorder := &actionRecorder{}
		e := agents.NewExecutor(a, agents.WithMaxConcurrentToolCalls(2), agents.WithMaxIterations(1),
			agents.WithCallbacksHandler(recorder), agents.WithReturnIntermediateSteps())
		start := time.Now()
		out, err := chains.Call(t.Context(), e, nil)
		require.ErrorIs(t, err, agents.ErrNotFinished)
		// The second call frees a slot at 2s, before the first finishes at 3s.
		require.Equal(t, 4*time.Second, time.Since(start))
		require.Equal(t, actions, recorder.actions)
		require.Equal(t, []schema.AgentStep{
			{Action: actions[0], Observation: "first"},
			{Action: actions[1], Observation: "second"},
			{Action: actions[2], Observation: "missing is not a valid tool, try another one"},
			{Action: actions[3], Observation: "last"},
		}, out["intermediateSteps"])
	})
}

func TestExecutorParallelToolError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		wantErr := errors.New("lookup failed")
		var stopped bool
		lookup := executorTool{"lookup", func(ctx context.Context, input string) (string, error) {
			switch input {
			case "wait":
				<-ctx.Done()
				time.Sleep(time.Second) // The executor must wait for cleanup.
				stopped = true
				return "", ctx.Err()
			case "fail":
				time.Sleep(time.Second)
				return "", wantErr
			default:
				t.Error("queued tool ran after failure")
				return "", nil
			}
		}}
		a := &testAgent{
			actions: []schema.AgentAction{
				{Tool: "lookup", ToolInput: "wait"},
				{Tool: "lookup", ToolInput: "fail"},
				{Tool: "lookup", ToolInput: "queued"},
			},
			tools: []tools.Tool{lookup},
		}
		recorder := &actionRecorder{}
		e := agents.NewExecutor(a, agents.WithMaxConcurrentToolCalls(2), agents.WithCallbacksHandler(recorder))
		_, err := chains.Call(t.Context(), e, nil)
		require.ErrorIs(t, err, wantErr)
		require.True(t, stopped)
		require.Equal(t, a.actions[:2], recorder.actions)
	})
}

func TestExecutorParallelToolCancellation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		lookup := executorTool{"lookup", func(ctx context.Context, _ string) (string, error) {
			<-ctx.Done()
			return "late result", nil
		}}
		a := &testAgent{
			actions: []schema.AgentAction{{Tool: "lookup"}, {Tool: "lookup"}, {Tool: "lookup"}},
			tools:   []tools.Tool{lookup},
		}
		recorder := &actionRecorder{}
		e := agents.NewExecutor(a, agents.WithMaxConcurrentToolCalls(2), agents.WithCallbacksHandler(recorder))
		_, err := chains.Call(ctx, e, nil)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Len(t, recorder.actions, 2)
		require.Equal(t, 1, a.numPlanCalls)
	})
}
