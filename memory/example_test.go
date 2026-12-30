package memory_test

import (
	"context"
	"fmt"

	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms/fake"
	"github.com/tmc/langchaingo/memory"
)

type memoryLogger struct{}

func (memoryLogger) HandleMemory(_ context.Context, op callbacks.MemoryOperation, err error) {
	fmt.Printf("%s success=%t\n", op, err == nil)
}

func ExampleWithCallbacks() {
	ctx := context.Background()
	mem := memory.WithCallbacks(memory.NewConversationBuffer(), memoryLogger{})
	chain := chains.NewConversation(fake.NewFakeLLM([]string{"Hello!"}), mem)

	if _, err := chains.Run(ctx, chain, "Hi"); err != nil {
		panic(err)
	}
	if err := mem.Clear(ctx); err != nil {
		panic(err)
	}
	// Output:
	// load success=true
	// save success=true
	// clear success=true
}
