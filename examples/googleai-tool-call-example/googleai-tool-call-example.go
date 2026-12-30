package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/googleai"
)

func main() {
	genaiKey := os.Getenv("GOOGLE_API_KEY")
	if genaiKey == "" {
		log.Fatal("please set GOOGLE_API_KEY")
	}

	ctx := context.Background()

	llm, err := googleai.New(ctx, googleai.WithAPIKey(genaiKey))
	if err != nil {
		log.Fatal(err)
	}

	resp, err := askWeather(ctx, llm)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("Response:")
	b, _ := json.MarshalIndent(resp.Choices[0], " ", "  ")
	fmt.Println(string(b))
}

func askWeather(ctx context.Context, llm llms.Model) (*llms.ContentResponse, error) {
	// The model can use getCurrentWeather to answer this question.
	messageHistory := []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, "What is the weather like in Chicago?"),
	}
	resp, err := llm.GenerateContent(ctx, messageHistory, llms.WithTools(availableTools))
	if err != nil {
		return nil, err
	}
	calls := resp.Choices[0].ToolCalls
	if len(calls) == 0 {
		return resp, nil
	}

	// Return one result per call, in order, in a single tool message.
	results := llms.MessageContent{Role: llms.ChatMessageTypeTool}
	for _, call := range calls {
		fn := call.FunctionCall
		if fn == nil || fn.Name != "getCurrentWeather" {
			return nil, fmt.Errorf("expected a getCurrentWeather function call")
		}

		var args struct {
			Location string `json:"location"`
		}
		if err := json.Unmarshal([]byte(fn.Arguments), &args); err != nil {
			return nil, err
		}

		// This example only has mock weather data for Chicago.
		weather := "Weather unavailable"
		city, _, _ := strings.Cut(args.Location, ",")
		if strings.EqualFold(strings.TrimSpace(city), "Chicago") {
			weather = "64 and sunny"
		}
		results.Parts = append(results.Parts, llms.ToolCallResponse{
			ToolCallID: call.ID,
			Name:       fn.Name,
			Content:    weather,
		})
	}

	messageHistory = append(messageHistory, resp.AssistantMessage(), results)
	return llm.GenerateContent(ctx, messageHistory, llms.WithTools(availableTools))
}

// availableTools simulates the tools/functions we're making available for
// the model.
var availableTools = []llms.Tool{
	{
		Type: "function",
		Function: &llms.FunctionDefinition{
			Name:        "getCurrentWeather",
			Description: "Get the current weather in a given location",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"location": map[string]any{
						"type":        "string",
						"description": "The city and state, e.g. San Francisco, CA",
					},
				},
				"required": []string{"location"},
			},
		},
	},
}
