package agents

import (
	"reflect"
	"slices"

	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/prompts"
)

func chatTemplate(prompt any) (prompts.ChatPromptTemplate, bool) {
	switch p := prompt.(type) {
	case prompts.ChatPromptTemplate:
		return p, true
	case *prompts.ChatPromptTemplate:
		if p != nil {
			return *p, true
		}
	}
	return prompts.ChatPromptTemplate{}, false
}

func nilMessage(v any) bool {
	rv := reflect.ValueOf(v)
	return v == nil || (rv.Kind() == reflect.Pointer && rv.IsNil())
}

// Bind only the message slots on a per-call copy. Text templates never
// receive a message list that they could render as a Go value.
type historySlot struct {
	messages []llms.ChatMessage
	matched  bool
}

func (h *historySlot) FormatMessages(map[string]any) ([]llms.ChatMessage, error) {
	return h.messages, nil
}

func (*historySlot) GetInputVariables() []string { return nil }

func (h *historySlot) bind(prompt *prompts.ChatPromptTemplate, key string) bool {
	prompt.Messages = slices.Clone(prompt.Messages)
	for i, msg := range prompt.Messages {
		if nilMessage(msg) {
			return false
		}
		if nested, ok := chatTemplate(msg); ok {
			if !h.bind(&nested, key) {
				return false
			}
			prompt.Messages[i] = nested
			continue
		}
		if !slices.Contains(msg.GetInputVariables(), key) {
			continue
		}
		switch msg.(type) {
		case prompts.MessagesPlaceholder, *prompts.MessagesPlaceholder:
			prompt.Messages[i] = h
			h.matched = true
		default:
			return false
		}
	}
	return true
}

func bindMessageHistory(agent Agent, key string, value any) (*OpenAIFunctionsAgent, bool) {
	a, ok := agent.(*OpenAIFunctionsAgent)
	if !ok || a == nil || key == agentScratchpad || key == "input" {
		return nil, false
	}
	prompt, ok := chatTemplate(a.Prompt)
	if !ok {
		return nil, false
	}
	history, ok := messageHistory(value)
	slot := historySlot{messages: history}
	if !ok || !slot.bind(&prompt, key) || !slot.matched {
		return nil, false
	}
	bound := *a
	bound.Prompt = prompt
	return &bound, true
}

// The scratchpad uses AIChatMessage.Content for action logs. Only genuine
// assistant text from history should accompany tool calls sent to the model.
type historyAssistant struct{ llms.AIChatMessage }

func messageHistory(value any) ([]llms.ChatMessage, bool) {
	history, ok := value.([]llms.ChatMessage)
	if !ok {
		return nil, false
	}
	history = slices.Clone(history)
	for i, msg := range history {
		if nilMessage(msg) {
			return nil, false
		}
		switch p := msg.(type) {
		case llms.FunctionChatMessage, *llms.FunctionChatMessage:
			return nil, false
		case *llms.AIChatMessage:
			history[i] = *p
		case *llms.ToolChatMessage:
			history[i] = *p
		}
		ai, ok := history[i].(llms.AIChatMessage)
		if !ok {
			continue
		}
		for _, call := range ai.ToolCalls {
			if call.FunctionCall == nil {
				return nil, false
			}
		}
		// OpenAI also reports the first tool call in FuncCall for compatibility.
		// A standalone or conflicting function call cannot be replayed this way.
		if ai.FunctionCall != nil && (len(ai.ToolCalls) == 0 || *ai.FunctionCall != *ai.ToolCalls[0].FunctionCall) {
			return nil, false
		}
		if ai.Content != "" && len(ai.ToolCalls) > 0 {
			history[i] = historyAssistant{ai}
		}
	}
	return history, true
}

// chains.Run asks for keys before the executor can validate message history.
// Avoid calling GetInputVariables on a nil formatter in a nested template.
func promptVariables(p interface{ GetInputVariables() []string }) []string {
	if nilMessage(p) {
		return nil
	}
	prompt, ok := chatTemplate(p)
	if !ok {
		return p.GetInputVariables()
	}
	var keys []string
	for _, msg := range prompt.Messages {
		for _, key := range promptVariables(msg) {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

func (m historyAssistant) messageContent() llms.MessageContent {
	content := llms.TextParts(m.GetType(), m.Content)
	for _, call := range m.ToolCalls {
		content.Parts = append(content.Parts, call)
	}
	return content
}
