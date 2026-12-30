package agents_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/fake"
	"github.com/tmc/langchaingo/memory"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/testing/llmtest"
	"github.com/tmc/langchaingo/tools"
)

type directTool struct {
	tools.Tool
	direct bool
}

func (t directTool) ReturnDirect() bool { return t.direct }

type advancingTool struct {
	mockTool
	actions []schema.AgentAction
}

func (t *advancingTool) Call(context.Context, string) (string, error) {
	// The planner reuses the same slot for its next action.
	t.actions[0] = schema.AgentAction{Tool: "calculator", ToolInput: "6*7"}
	return "queued", nil
}

func TestExecutorReturnDirectUsesExecutedAction(t *testing.T) {
	t.Parallel()
	actions := []schema.AgentAction{{Tool: "advance"}}
	advance := &advancingTool{mockTool: mockTool{name: "advance"}, actions: actions}
	agent := &testAgent{
		actions: actions, outputKeys: []string{"answer"},
		tools: []tools.Tool{advance, directTool{tools.Calculator{}, true}},
	}
	executor := agents.NewExecutor(agent, agents.WithMaxIterations(2))
	result, err := chains.Call(context.Background(), executor, nil)
	require.NoError(t, err)
	require.Equal(t, "42", result["answer"])
	require.Equal(t, 2, agent.numPlanCalls)
}

func TestExecutorReturnDirect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	call := llms.ToolCall{
		ID: "first", Type: "function",
		FunctionCall: &llms.FunctionCall{Name: "calculator", Arguments: `{"__arg1":"6*7"}`},
	}
	model := &llmtest.MockLLM{GenerateResponse: &llms.ContentResponse{
		Choices: []*llms.ContentChoice{{ToolCalls: []llms.ToolCall{call}}},
	}}
	calc := directTool{tools.Calculator{}, true}
	agent := agents.NewOpenAIFunctionsAgent(model, []tools.Tool{calc}, agents.WithOutputKey("answer"))
	cb := &recordingCallbackHandler{}
	mem := memory.NewConversationBuffer()
	executor := agents.NewExecutor(agent, agents.WithMaxIterations(1), agents.WithMemory(mem), agents.WithCallbacksHandler(cb))

	result, err := chains.Run(ctx, executor, "What is six times seven?")
	require.NoError(t, err)
	require.Equal(t, "42", result)
	require.Equal(t, 1, model.GenerateCount)
	require.Equal(t, []string{"calculator"}, cb.actions)
	require.Equal(t, 1, cb.finishes)
	history, err := mem.ChatHistory.Messages(ctx)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, "42", history[1].GetContent())
}

func TestExecutorReturnDirectAfterStep(t *testing.T) {
	t.Parallel()
	model := fake.NewFakeLLM([]string{
		"Action: lookup\nAction Input: price",
		"Action: Calculator\nAction Input: 20+3",
		"Final Answer: should not rephrase the result",
	})
	var input string
	agent := agents.NewOneShotAgent(model, []tools.Tool{
		&mockTool{name: "lookup", receivedInputPtr: &input},
		directTool{tools.Calculator{}, true},
	})
	executor := agents.NewExecutor(agent, agents.WithReturnIntermediateSteps())

	result, err := chains.Call(context.Background(), executor, map[string]any{"input": "Price with tax?"})
	require.NoError(t, err)
	require.Equal(t, "23", result["output"])
	steps := result["intermediateSteps"].([]schema.AgentStep)
	require.Len(t, steps, 2)
	require.Equal(t, "mock result", steps[0].Observation)
	require.Equal(t, "23", steps[1].Observation)
}

func TestExecutorReturnDirectContinuesPlanning(t *testing.T) {
	t.Parallel()
	single := []schema.AgentAction{{Tool: "calculator", ToolInput: "1+2"}}
	batch := []schema.AgentAction{single[0], {Tool: "calculator", ToolInput: "3+4"}}
	keys := []string{"output"}
	calc := directTool{tools.Calculator{}, true}
	for _, tc := range []struct {
		name    string
		tool    tools.Tool
		actions []schema.AgentAction
		outputs []string
	}{
		{"ordinary tool", tools.Calculator{}, single, keys},
		{"disabled", directTool{tools.Calculator{}, false}, single, keys},
		{"multiple actions", calc, batch, keys},
		{"multiple outputs", calc, single, []string{"answer", "sources"}},
		{"no output key", calc, single, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			agent := &testAgent{actions: tc.actions, tools: []tools.Tool{tc.tool}, outputKeys: tc.outputs}
			executor := agents.NewExecutor(agent, agents.WithMaxIterations(2))
			_, err := chains.Call(context.Background(), executor, nil)
			require.ErrorIs(t, err, agents.ErrNotFinished)
			require.Equal(t, 2, agent.numPlanCalls)
			require.Len(t, agent.recordedIntermediateSteps, len(tc.actions))
		})
	}
}

func TestExecutorReturnDirectCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got string
	tool := &cancelingTool{mockTool: mockTool{name: "echo", receivedInputPtr: &got}, cancel: cancel}
	model := fake.NewFakeLLM([]string{"Action: echo\nAction Input: hello"})
	agent := agents.NewOneShotAgent(model, []tools.Tool{directTool{tool, true}})
	cb := &recordingCallbackHandler{}
	executor := agents.NewExecutor(agent, agents.WithCallbacksHandler(cb))

	_, err := chains.Run(ctx, executor, "Echo hello")
	require.Equal(t, "hello", got)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, cb.finishes)
}
