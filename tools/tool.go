package tools

import "context"

// Tool is a tool for the llm agent to interact with different applications.
type Tool interface {
	Name() string
	Description() string
	Call(ctx context.Context, input string) (string, error)
}

// DirectReturnTool lets a tool provide the final answer without another
// planning step. If ReturnDirect reports true, the agent executor returns
// the successful tool result verbatim when the plan contains a single
// action and the agent declares a single output key.
type DirectReturnTool interface {
	Tool
	ReturnDirect() bool
}
