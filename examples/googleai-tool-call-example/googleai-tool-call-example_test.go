package main

import (
	"context"
	"reflect"
	"testing"

	"github.com/tmc/langchaingo/llms"
)

type weatherModel struct {
	llms.Model
	first    llms.ContentChoice
	requests [][]llms.MessageContent
}

func (m *weatherModel) GenerateContent(_ context.Context, messages []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	m.requests = append(m.requests, messages)
	choice := &m.first
	if len(m.requests) > 1 {
		choice = &llms.ContentChoice{Content: "Final answer"}
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{choice}}, nil
}

func TestParallelWeatherCalls(t *testing.T) {
	calls := []llms.ToolCall{
		{ID: "a", FunctionCall: &llms.FunctionCall{Name: "getCurrentWeather", Arguments: `{"location":"chicago, IL"}`}},
		{ID: "b", FunctionCall: &llms.FunctionCall{Name: "getCurrentWeather", Arguments: `{"location":"Madison"}`}},
	}
	model := &weatherModel{first: llms.ContentChoice{ToolCalls: calls}}
	resp, err := askWeather(t.Context(), model)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 2 || resp.Choices[0].Content != "Final answer" {
		t.Fatal("expected the model's answer after one tool turn")
	}
	want := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "What is the weather like in Chicago?"),
		{Role: llms.ChatMessageTypeAI, Parts: []llms.ContentPart{calls[0], calls[1]}},
		{Role: llms.ChatMessageTypeTool, Parts: []llms.ContentPart{
			llms.ToolCallResponse{ToolCallID: "a", Name: "getCurrentWeather", Content: "64 and sunny"},
			llms.ToolCallResponse{ToolCallID: "b", Name: "getCurrentWeather", Content: "Weather unavailable"},
		}},
	}
	if got := model.requests[1]; !reflect.DeepEqual(got, want) {
		t.Errorf("second request = %#v, want %#v", got, want)
	}
}

func TestDirectWeatherAnswer(t *testing.T) {
	model := &weatherModel{first: llms.ContentChoice{Content: "Direct answer"}}
	resp, err := askWeather(t.Context(), model)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 1 || resp.Choices[0].Content != "Direct answer" {
		t.Errorf("got %q after %d requests, want the first answer without a follow-up", resp.Choices[0].Content, len(model.requests))
	}
}
