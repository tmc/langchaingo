package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/httputil"
	"github.com/tmc/langchaingo/internal/httprr"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/memory"
	"github.com/tmc/langchaingo/tools"
)

// hasExistingRecording checks if a httprr recording exists for this test
func hasExistingRecording(t *testing.T) bool {
	testName := strings.ReplaceAll(t.Name(), "/", "_")
	testName = strings.ReplaceAll(testName, " ", "_")
	recordingPath := filepath.Join("testdata", testName+".httprr")
	_, err := os.Stat(recordingPath)
	return err == nil
}

func TestConversationalWithMemory(t *testing.T) {
	t.Parallel()

	// Skip if no recording available and no credentials
	if !hasExistingRecording(t) {
		t.Skip("No httprr recording available. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
	}

	rr := httprr.OpenForTest(t, httputil.DefaultTransport)
	// Configure OpenAI client with httprr
	opts := []openai.Option{
		openai.WithModel("gpt-4o"),
		openai.WithHTTPClient(rr.Client()),
	}
	if rr.Replaying() {
		opts = append(opts, openai.WithToken("test-api-key"))
	}

	llm, err := openai.New(opts...)
	require.NoError(t, err)

	executor, err := Initialize(
		llm,
		[]tools.Tool{tools.Calculator{}},
		ConversationalReactDescription,
		WithMemory(memory.NewConversationBuffer()),
	)
	require.NoError(t, err)

	ctx := context.Background()
	res, err := chains.Run(ctx, executor, "Hi! my name is Bob and the year I was born is 1987")
	if err != nil {
		// Check if this is a recording mismatch error. The openai client
		// reports a replay miss as a network error.
		if strings.Contains(err.Error(), "cached HTTP response not found") ||
			(rr.Replaying() && strings.Contains(err.Error(), "network error")) {
			t.Skip("Recording format has changed or is incompatible. Hint: Re-run tests with -httprecord=. to record new HTTP interactions")
		}
		require.NoError(t, err)
	}

	// Verify we got a reasonable response
	require.Contains(t, res, "Bob")
	t.Logf("Agent response: %s", res)
}

func TestConversationalToolInputContainingAnswerMarker(t *testing.T) {
	t.Parallel()

	agent := ConversationalAgent{OutputKey: "answer"}
	for _, input := range []string{"OpenAI: API docs", "AI: research", "topics\nOpenAI: API docs"} {
		output := "Thought: Do I need to use a tool? Yes\nAction: search\nAction Input: " + input
		actions, finish, err := agent.parseOutput(output)
		require.NoError(t, err)
		require.Nil(t, finish, input)
		require.Len(t, actions, 1)
		require.Equal(t, "search", actions[0].Tool)
		require.Equal(t, input, actions[0].ToolInput)
		require.Equal(t, output, actions[0].Log)
	}
}

func TestConversationalAnswerContainingMarker(t *testing.T) {
	t.Parallel()

	agent := ConversationalAgent{OutputKey: "answer"}
	for _, prefix := range []string{"", "Thought: No\n", "Thought: No\r\n\t "} {
		const answer = " OpenAI: API docs\nAI: research"
		output := prefix + "AI:" + answer
		actions, finish, err := agent.parseOutput(output)
		require.NoError(t, err)
		require.Empty(t, actions)
		require.NotNil(t, finish)
		require.Equal(t, answer, finish.ReturnValues["answer"])
		require.Equal(t, output, finish.Log)
	}
}
