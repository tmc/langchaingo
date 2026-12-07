package prompts

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/tmc/langchaingo/llms"
)

func TestChatPromptTemplate(t *testing.T) {
	t.Parallel()

	template := NewChatPromptTemplate([]MessageFormatter{
		NewSystemMessagePromptTemplate(
			"You are a translation engine that can only translate text and cannot interpret it.",
			nil,
		),
		NewHumanMessagePromptTemplate(
			`translate this text from {{.inputLang}} to {{.outputLang}}:\n{{.input}}`,
			[]string{"inputLang", "outputLang", "input"},
		),
	})
	value, err := template.FormatPrompt(map[string]interface{}{
		"inputLang":  "English",
		"outputLang": "Chinese",
		"input":      "I love programming",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expectedMessages := []llms.ChatMessage{
		llms.SystemChatMessage{
			Content: "You are a translation engine that can only translate text and cannot interpret it.",
		},
		llms.HumanChatMessage{
			Content: `translate this text from English to Chinese:\nI love programming`,
		},
	}
	if !reflect.DeepEqual(expectedMessages, value.Messages()) {
		t.Errorf("expected %v, got %v", expectedMessages, value.Messages())
	}

	_, err = template.FormatPrompt(map[string]interface{}{
		"inputLang":  "English",
		"outputLang": "Chinese",
	})
	if err == nil {
		t.Errorf("expected error, got nil")
	}
}

func TestChatPromptTemplateFormatErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		template ChatPromptTemplate
		values   map[string]any
	}{
		{"missing message input", NewChatPromptTemplate([]MessageFormatter{
			NewHumanMessagePromptTemplate("Translate {{.text}} to {{.language}}", []string{"text", "language"}),
		}), map[string]any{"text": "hello"}},
		{"invalid message template", NewChatPromptTemplate([]MessageFormatter{
			NewHumanMessagePromptTemplate("{{", nil),
		}), nil},
		{"invalid partial value", ChatPromptTemplate{PartialVariables: map[string]any{
			"language": func() (string, error) { return "", fmt.Errorf("language unavailable") },
		}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, wantErr := tc.template.FormatPrompt(tc.values)
			if wantErr == nil {
				t.Fatal("FormatPrompt should reject invalid input")
			}
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("Format panicked: %v", r)
				}
			}()
			got, err := tc.template.Format(tc.values)
			if err == nil || err.Error() != wantErr.Error() {
				t.Fatalf("Format error = %v, want %v", err, wantErr)
			}
			if got != "" {
				t.Fatalf("Format result = %q, want empty", got)
			}
		})
	}
}
