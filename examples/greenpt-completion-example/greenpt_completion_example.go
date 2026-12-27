package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/openai"
)

func main() {
	key := os.Getenv("GREENPT_API_KEY")
	if key == "" {
		log.Fatal("set GREENPT_API_KEY before running this example")
	}

	model, err := openai.New(
		openai.WithBaseURL("https://api.greenpt.ai/v1"),
		openai.WithToken(key),
		// With API credits, you can also use "glm-5.4".
		openai.WithModel("deepseek-v4.1-flash-1214"),
	)
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	answer, err := llms.GenerateFromSinglePrompt(ctx, model,
		"How does a buffered channel differ from an unbuffered channel in Go?")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer)
}
