package memory

import (
	"context"

	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/schema"
)

type memoryWithCallbacks struct {
	schema.Memory
	handler callbacks.MemoryHandler
}

// WithCallbacks wraps mem to report each load, save and clear to handler.
// The handler runs once after each operation, before the wrapper returns,
// with the caller's context, the operation and its original error.
// If handler is nil, WithCallbacks returns mem unchanged.
func WithCallbacks(mem schema.Memory, handler callbacks.MemoryHandler) schema.Memory {
	if handler == nil {
		return mem
	}
	return &memoryWithCallbacks{Memory: mem, handler: handler}
}

func (m *memoryWithCallbacks) LoadMemoryVariables(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	values, err := m.Memory.LoadMemoryVariables(ctx, inputs)
	m.handler.HandleMemory(ctx, callbacks.MemoryLoad, err)
	return values, err
}

func (m *memoryWithCallbacks) SaveContext(ctx context.Context, inputs, outputs map[string]any) error {
	err := m.Memory.SaveContext(ctx, inputs, outputs)
	m.handler.HandleMemory(ctx, callbacks.MemorySave, err)
	return err
}

func (m *memoryWithCallbacks) Clear(ctx context.Context) error {
	err := m.Memory.Clear(ctx)
	m.handler.HandleMemory(ctx, callbacks.MemoryClear, err)
	return err
}
