package memory_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/memory"
	"github.com/tmc/langchaingo/schema"
)

type memoryEvent struct {
	ctx context.Context
	op  callbacks.MemoryOperation
	err error
}

type memoryRecorder struct {
	callbacks.SimpleHandler
	events []memoryEvent
}

func (r *memoryRecorder) HandleMemory(ctx context.Context, op callbacks.MemoryOperation, err error) {
	r.events = append(r.events, memoryEvent{ctx, op, err})
}

func TestWithNilMemoryHandler(t *testing.T) {
	t.Parallel()

	mem := memory.NewConversationBuffer()
	require.Same(t, mem, memory.WithCallbacks(mem, nil))
}

func TestMemoryCallbacks(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	first, second := &memoryRecorder{}, &memoryRecorder{}
	handler := callbacks.CombiningHandler{Callbacks: []callbacks.Handler{first, callbacks.SimpleHandler{}, second}}
	mem := memory.WithCallbacks(memory.NewConversationBuffer(memory.WithMemoryKey("chat")), handler)
	require.Equal(t, "chat", mem.GetMemoryKey(ctx))
	require.Equal(t, []string{"chat"}, mem.MemoryVariables(ctx))

	require.NoError(t, mem.SaveContext(ctx, map[string]any{"input": "hi"}, map[string]any{"text": "hello"}))
	require.NoError(t, mem.SaveContext(ctx, map[string]any{"input": "bye"}, map[string]any{"text": "goodbye"}))
	values, err := mem.LoadMemoryVariables(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, "Human: hi\nAI: hello\nHuman: bye\nAI: goodbye", values["chat"])

	require.NoError(t, mem.Clear(ctx))
	values, err = mem.LoadMemoryVariables(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, "", values["chat"])

	want := []memoryEvent{
		{ctx, callbacks.MemorySave, nil},
		{ctx, callbacks.MemorySave, nil},
		{ctx, callbacks.MemoryLoad, nil},
		{ctx, callbacks.MemoryClear, nil},
		{ctx, callbacks.MemoryLoad, nil},
	}
	require.Equal(t, want, first.events)
	require.Equal(t, want, second.events)
}

type failingHistory struct {
	schema.ChatMessageHistory
	err error
}

func (h failingHistory) Messages(context.Context) ([]llms.ChatMessage, error) {
	return nil, h.err
}

func (h failingHistory) Clear(context.Context) error {
	return h.err
}

func TestMemoryCallbackErrors(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	failure := errors.New("history unavailable")
	history := failingHistory{memory.NewChatMessageHistory(), failure}
	buffer := memory.NewConversationWindowBuffer(1, memory.WithChatHistory(history))
	recorder := &memoryRecorder{}
	mem := memory.WithCallbacks(buffer, callbacks.CombiningHandler{Callbacks: []callbacks.Handler{recorder}})

	values, err := mem.LoadMemoryVariables(ctx, nil)
	require.Nil(t, values)
	require.Same(t, failure, err)

	// The window buffer appends the turn before it reads the history for pruning.
	err = mem.SaveContext(ctx, map[string]any{"input": "hi"}, map[string]any{"text": "hello"})
	require.Same(t, failure, err)
	require.Same(t, failure, mem.Clear(ctx))

	want := []callbacks.MemoryOperation{callbacks.MemoryLoad, callbacks.MemorySave, callbacks.MemoryClear}
	require.Len(t, recorder.events, len(want))
	for i, op := range want {
		require.Equal(t, op, recorder.events[i].op)
		require.Same(t, ctx, recorder.events[i].ctx)
		require.Same(t, failure, recorder.events[i].err)
	}
}
