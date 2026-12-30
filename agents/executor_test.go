package agents_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/internal/httprr"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/prompts"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/tools"
	"github.com/tmc/langchaingo/tools/serpapi"
)

type testAgent struct {
	actions    []schema.AgentAction
	finish     *schema.AgentFinish
	err        error
	inputKeys  []string
	outputKeys []string
	tools      []tools.Tool
	onPlan     func()

	recordedIntermediateSteps []schema.AgentStep
	recordedInputs            map[string]string
	numPlanCalls              int
}

func (a *testAgent) Plan(
	_ context.Context,
	intermediateSteps []schema.AgentStep,
	inputs map[string]string,
	_ ...chains.ChainCallOption,
) ([]schema.AgentAction, *schema.AgentFinish, error) {
	a.recordedIntermediateSteps = intermediateSteps
	a.recordedInputs = inputs
	a.numPlanCalls++
	if a.onPlan != nil {
		a.onPlan()
	}

	return a.actions, a.finish, a.err
}

func (a testAgent) GetInputKeys() []string {
	return a.inputKeys
}

func (a testAgent) GetOutputKeys() []string {
	return a.outputKeys
}

func (a *testAgent) GetTools() []tools.Tool {
	return a.tools
}

func TestExecutorWithErrorHandler(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	a := &testAgent{
		err: agents.ErrUnableToParseOutput,
	}
	executor := agents.NewExecutor(
		a,
		agents.WithMaxIterations(3),
		agents.WithParserErrorHandler(agents.NewParserErrorHandler(nil)),
	)

	_, err := chains.Call(ctx, executor, nil)
	require.ErrorIs(t, err, agents.ErrNotFinished)
	require.Equal(t, 3, a.numPlanCalls)
	require.Equal(t, []schema.AgentStep{
		{Observation: agents.ErrUnableToParseOutput.Error()},
		{Observation: agents.ErrUnableToParseOutput.Error()},
	}, a.recordedIntermediateSteps)
}

func TestExecutorWithMRKLAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Skip if no recording available and no credentials
	if !hasExistingRecording(t) {
		t.Skip("No httprr recording available. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
	}

	rr := httprr.OpenForTest(t, http.DefaultTransport)

	// Configure OpenAI client with httprr
	opts := []openai.Option{
		openai.WithModel("gpt-4"),
		openai.WithHTTPClient(rr.Client()),
	}
	if rr.Replaying() {
		opts = append(opts, openai.WithToken("test-api-key"))
	}

	llm, err := openai.New(opts...)
	require.NoError(t, err)

	serpapiOpts := []serpapi.Option{serpapi.WithHTTPClient(rr.Client())}
	if rr.Replaying() {
		serpapiOpts = append(serpapiOpts, serpapi.WithAPIKey("test-api-key"))
	}
	searchTool, err := serpapi.New(serpapiOpts...)
	require.NoError(t, err)

	calculator := tools.Calculator{}

	a, err := agents.Initialize(
		llm,
		[]tools.Tool{searchTool, calculator},
		agents.ZeroShotReactDescription,
	)
	require.NoError(t, err)

	result, err := chains.Run(ctx, a, "What is 5 plus 3? Please calculate this.") //nolint:lll
	if err != nil {
		// Check if this is a recording mismatch error. The openai client
		// reports a replay miss as a network error.
		if strings.Contains(err.Error(), "cached HTTP response not found") ||
			(rr.Replaying() && strings.Contains(err.Error(), "network error")) {
			t.Skip("Recording format has changed or is incompatible. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
		}
		require.NoError(t, err)
	}

	t.Logf("MRKL Agent response: %s", result)
	// Simple calculation: 5 + 3 = 8
	require.True(t, strings.Contains(result, "8"), "expected calculation result 8 in response")
}

func TestExecutorWithOpenAIFunctionAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Skip if no recording available and no credentials
	if !hasExistingRecording(t) {
		t.Skip("No httprr recording available. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
	}

	rr := httprr.OpenForTest(t, http.DefaultTransport)

	// Configure OpenAI client with httprr
	opts := []openai.Option{
		openai.WithModel("gpt-4"),
		openai.WithHTTPClient(rr.Client()),
	}
	if rr.Replaying() {
		opts = append(opts, openai.WithToken("test-api-key"))
	}

	llm, err := openai.New(opts...)
	require.NoError(t, err)

	serpapiOpts := []serpapi.Option{serpapi.WithHTTPClient(rr.Client())}
	if rr.Replaying() {
		serpapiOpts = append(serpapiOpts, serpapi.WithAPIKey("test-api-key"))
	}
	searchTool, err := serpapi.New(serpapiOpts...)
	require.NoError(t, err)

	calculator := tools.Calculator{}

	toolList := []tools.Tool{searchTool, calculator}

	a := agents.NewOpenAIFunctionsAgent(llm,
		toolList,
		agents.NewOpenAIOption().WithSystemMessage("you are a helpful assistant"),
		agents.NewOpenAIOption().WithExtraMessages([]prompts.MessageFormatter{
			prompts.NewHumanMessagePromptTemplate("please be strict", nil),
		}),
	)

	e := agents.NewExecutor(a)
	require.NoError(t, err)

	result, err := chains.Run(ctx, e, "when was the Go programming language tagged version 1.0?") //nolint:lll
	if err != nil {
		// Check if this is a recording mismatch error. The openai client
		// reports a replay miss as a network error.
		if strings.Contains(err.Error(), "cached HTTP response not found") ||
			(rr.Replaying() && strings.Contains(err.Error(), "network error")) {
			t.Skip("Recording format has changed or is incompatible. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
		}
		require.NoError(t, err)
	}

	t.Logf("Result: %s", result)

	require.True(t, strings.Contains(result, "2012") || strings.Contains(result, "March"),
		"correct answer 2012 or March not in response")
}

// TestExecutorWithOpenAIFunctionAgent_MultiParamTool is an httprr
// integration test that exercises the multi-parameter tool path against a real
// OpenAI-style model. By default it replays a recorded interaction; re-record
// against the real API with:
//
//	go test ./agents/ -run 'TestExecutorWithOpenAIFunctionAgent_MultiParamTool' -httprecord=.
func TestExecutorWithOpenAIFunctionAgent_MultiParamTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Skip if no recording available and no credentials.
	if !hasExistingRecording(t) {
		t.Skip("No httprr recording available. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
	}

	rr := httprr.OpenForTest(t, http.DefaultTransport)

	// Configure OpenAI client with httprr.
	opts := []openai.Option{
		openai.WithModel("deepseek-v4-pro"),
		openai.WithHTTPClient(rr.Client()),
		openai.WithBaseURL("https://api.deepseek.com"),
	}
	if rr.Replaying() {
		opts = append(opts, openai.WithToken("OPENAI_API_KEY"))
	}

	llm, err := openai.New(opts...)
	require.NoError(t, err)

	// Multi-parameter tool: its JSON Schema declares both city and unit.
	agent := agents.NewOpenAIFunctionsAgent(
		llm,
		[]tools.Tool{tools.WeatherTool{}},
		agents.NewOpenAIOption().WithSystemMessage("You are a helpful weather assistant. Use tools to answer the request of the weather"),
	)
	executor := agents.NewExecutor(agent)

	result, err := chains.Run(ctx, executor, "What is the current weather in Seattle, in celsius?")
	if err != nil {
		// Check if this is a recording mismatch error.
		if strings.Contains(err.Error(), "cached HTTP response not found") {
			t.Skip("Recording format has changed or is incompatible. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
		}
		require.NoError(t, err)
	}

	t.Logf("Agent response: %s", result)
	require.Contains(t, result, "Seattle")
}

// mockTool implements the tools.Tool interface for testing
type mockTool struct {
	name             string
	description      string
	receivedInputPtr *string
}

func (m *mockTool) Name() string {
	return m.name
}

func (m *mockTool) Description() string {
	return m.description
}

func (m *mockTool) Call(_ context.Context, input string) (string, error) {
	*m.receivedInputPtr = input
	return "mock result", nil
}

func TestExecutorTrimsObservationSuffix(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Create a mock tool that records what input it receives
	var receivedInput string
	mockToolInst := &mockTool{
		name:             "mock_tool",
		description:      "A mock tool for testing",
		receivedInputPtr: &receivedInput,
	}

	// Create a test agent that returns an action with trailing "\nObservation:"
	testAgent := &testAgent{
		actions: []schema.AgentAction{
			{
				Tool:      "mock_tool",
				ToolInput: "test input\nObservation:",
				Log:       "Action: mock_tool\nAction Input: test input\nObservation:",
			},
		},
		inputKeys:  []string{"input"},
		outputKeys: []string{"output"},
		tools:      []tools.Tool{mockToolInst},
	}

	executor := agents.NewExecutor(testAgent, agents.WithMaxIterations(1))

	_, err := chains.Call(ctx, executor, map[string]any{"input": "test question"})
	// We expect ErrNotFinished since our test agent doesn't provide a finish action
	require.ErrorIs(t, err, agents.ErrNotFinished)

	// Verify that the tool received the input with "\nObservation:" trimmed off
	require.Equal(t, "test input", receivedInput, "Tool should receive input with \\nObservation: suffix trimmed")
}

type cancelingTool struct {
	mockTool
	cancel context.CancelFunc
}

func (m *cancelingTool) Call(ctx context.Context, input string) (string, error) {
	m.cancel()
	return m.mockTool.Call(ctx, input)
}

type recordingCallbackHandler struct {
	callbacks.SimpleHandler
	actions  []string
	finishes int
}

func (h *recordingCallbackHandler) HandleAgentAction(_ context.Context, action schema.AgentAction) {
	h.actions = append(h.actions, action.Tool)
}

func (h *recordingCallbackHandler) HandleAgentFinish(_ context.Context, _ schema.AgentFinish) {
	h.finishes++
}

func TestExecutorStopsBetweenActionsOnCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var first, second string
	cb := &recordingCallbackHandler{}
	a := &testAgent{
		actions: []schema.AgentAction{
			{Tool: "first", ToolInput: "start"},
			{Tool: "second", ToolInput: "unexpected"},
		},
		tools: []tools.Tool{
			&cancelingTool{mockTool: mockTool{name: "first", receivedInputPtr: &first}, cancel: cancel},
			&mockTool{name: "second", receivedInputPtr: &second},
		},
	}
	res, err := agents.NewExecutor(a, agents.WithMaxIterations(1), agents.WithCallbacksHandler(cb)).Call(ctx, nil)
	require.Equal(t, "start", first)
	require.Empty(t, second)
	require.Equal(t, []string{"first"}, cb.actions)
	require.Zero(t, cb.finishes)
	require.Nil(t, res)
	require.ErrorIs(t, err, context.Canceled)
}

func TestExecutorSkipsPlanningOnCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cb := &recordingCallbackHandler{}
	a := &testAgent{}
	res, err := agents.NewExecutor(a, agents.WithCallbacksHandler(cb)).Call(ctx, nil)
	require.Zero(t, a.numPlanCalls)
	require.Zero(t, cb.finishes)
	require.Nil(t, res)
	require.ErrorIs(t, err, context.Canceled)
}

func TestExecutorSkipsPlanningOnDeadlineExceeded(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	a := &testAgent{}
	res, err := agents.NewExecutor(a).Call(ctx, nil)
	require.Zero(t, a.numPlanCalls)
	require.Nil(t, res)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestExecutorStopsBetweenIterationsOnCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var first string
	a := &testAgent{
		actions: []schema.AgentAction{
			{Tool: "first", ToolInput: "step1"},
		},
		tools: []tools.Tool{
			&cancelingTool{mockTool: mockTool{name: "first", receivedInputPtr: &first}, cancel: cancel},
		},
	}
	res, err := agents.NewExecutor(a, agents.WithMaxIterations(2)).Call(ctx, nil)
	require.Equal(t, 1, a.numPlanCalls)
	require.Equal(t, "step1", first)
	require.Nil(t, res)
	require.ErrorIs(t, err, context.Canceled)
}

func TestExecutorStopsBeforeFirstActionWhenPlanCancels(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var first string
	cb := &recordingCallbackHandler{}
	a := &testAgent{
		actions: []schema.AgentAction{
			{Tool: "first", ToolInput: "unexpected"},
		},
		tools: []tools.Tool{
			&mockTool{name: "first", receivedInputPtr: &first},
		},
		onPlan: cancel,
	}
	res, err := agents.NewExecutor(a, agents.WithMaxIterations(1), agents.WithCallbacksHandler(cb)).Call(ctx, nil)
	require.Equal(t, 1, a.numPlanCalls)
	require.Empty(t, first)
	require.Empty(t, cb.actions)
	require.Zero(t, cb.finishes)
	require.Nil(t, res)
	require.ErrorIs(t, err, context.Canceled)
}
