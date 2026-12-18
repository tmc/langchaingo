package prompts

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// nolint: funlen
func TestFewShotPrompt_Format(t *testing.T) {
	examplePrompt := NewPromptTemplate("{{.question}}: {{.answer}}", []string{"question", "answer"})
	t.Parallel()
	testCases := []struct {
		name             string
		examplePrompt    PromptTemplate
		examples         []map[string]string
		prefix           string
		suffix           string
		input            map[string]interface{}
		partialInput     map[string]interface{}
		exampleSeparator string
		templateFormat   TemplateFormat
		validateTemplate bool
		wantErr          bool
		expected         string
	}{
		{
			"prefix only", examplePrompt,
			[]map[string]string{},
			"This is a {{.foo}} test.", "",
			map[string]interface{}{"foo": "bar"},
			nil,
			"",
			TemplateFormatGoTemplate,
			true,
			false,
			"This is a bar test.",
		},
		{
			"suffix only", examplePrompt,
			[]map[string]string{},
			"", "This is a {{.foo}} test.",
			map[string]interface{}{"foo": "bar"},
			nil,
			"",
			TemplateFormatGoTemplate,
			true,
			false,
			"This is a bar test.",
		},
		{
			"insufficient InputVariables w err",
			examplePrompt,
			[]map[string]string{},
			"",
			"This is a {{.foo}} test.",
			map[string]interface{}{"bar": "bar"},
			nil,
			"",
			TemplateFormatGoTemplate,
			true,
			true,
			`template validation failed: suffix: template execution failure: template: template:1:12: executing "template" at <.foo>: map has no entry for key "foo"`,
		},
		{
			"inputVariables neither Examples nor ExampleSelector w err",
			examplePrompt,
			nil,
			"",
			"",
			map[string]interface{}{"bar": "bar"},
			nil,
			"",
			TemplateFormatGoTemplate,
			true,
			true,
			ErrNoExample.Error(),
		},
		{
			"functionality test",
			examplePrompt,
			[]map[string]string{{"question": "foo", "answer": "bar"}, {"question": "baz", "answer": "foo"}},
			"This is a test about {{.content}}.",
			"Now you try to talk about {{.new_content}}.",
			map[string]interface{}{"content": "animals", "new_content": "party"},
			nil,
			"\n",
			TemplateFormatGoTemplate,
			true,
			false,
			"This is a test about animals.\nfoo: bar\nbaz: foo\nNow you try to talk about party.",
		},
		{
			"functionality test with partial input",
			examplePrompt,
			[]map[string]string{{"question": "foo", "answer": "bar"}, {"question": "baz", "answer": "foo"}},
			"This is a test about {{.content}}.",
			"Now you try to talk about {{.new_content}}.",
			map[string]interface{}{"content": "animals"},
			map[string]interface{}{"new_content": func() string { return "party" }},
			"\n",
			TemplateFormatGoTemplate,
			true,
			false,
			"This is a test about animals.\nfoo: bar\nbaz: foo\nNow you try to talk about party.",
		},
		{
			"invalid template w err",
			examplePrompt,
			[]map[string]string{{"question": "foo", "answer": "bar"}, {"question": "baz", "answer": "foo"}},
			"This is a test about {{.wrong_content}}.",
			"Now you try to talk about {{.new_content}}.",
			map[string]interface{}{"content": "animals"},
			map[string]interface{}{"new_content": func() string { return "party" }},
			"\n",
			TemplateFormatGoTemplate,
			true,
			true,
			"template validation failed: prefix: template execution failure: template: template:1:23: executing \"template\" at <.wrong_content>: map has no entry for key " +
				"\"wrong_content\"",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			t.Helper()
			p, err := NewFewShotPrompt(tc.examplePrompt, tc.examples, nil, tc.prefix, tc.suffix,
				getMapKeys(tc.input), tc.partialInput, tc.exampleSeparator, tc.templateFormat, tc.validateTemplate)
			if tc.wantErr {
				checkError(t, err, tc.expected)
				return
			}
			got, err := p.Format(tc.input)
			if checkError(t, err, "") {
				return
			}
			if diff := cmp.Diff(tc.expected, got); diff != "" {
				t.Errorf("unexpected prompt output (-want +got):\n%s", diff)
			}
		})
	}
}

func checkError(t *testing.T, err error, expected string) bool {
	t.Helper()
	if err != nil {
		if expected != "" && err.Error() != expected {
			t.Errorf("unexpected error: got %q, want %q", err.Error(), expected)
		}
		return true
	}
	return false
}

// staticExampleSelector returns a fixed set of examples, standing in for a
// selector backed by data the application does not control.
type staticExampleSelector struct {
	examples []map[string]string
}

func (s staticExampleSelector) AddExample(map[string]string) string {
	return ""
}

func (s staticExampleSelector) SelectExamples(map[string]string) []map[string]string {
	return s.examples
}

// TestFewShotPrompt_FormatDoesNotRenderExampleData checks that example values
// are treated as data: once an example has been formatted, its output must not
// be parsed as a template again.
//
//nolint:funlen // TestFewShotPrompt_FormatDoesNotRenderExampleData is a table of cases.
func TestFewShotPrompt_FormatDoesNotRenderExampleData(t *testing.T) {
	t.Parallel()

	goExamplePrompt := NewPromptTemplate("Q: {{.question}}", []string{"question"})
	jinja2ExamplePrompt := PromptTemplate{
		Template:       "Q: {{ question }}",
		InputVariables: []string{"question"},
		TemplateFormat: TemplateFormatJinja2,
	}
	fstringExamplePrompt := PromptTemplate{
		Template:       "Q: {question}",
		InputVariables: []string{"question"},
		TemplateFormat: TemplateFormatFString,
	}

	testCases := []struct {
		name           string
		examplePrompt  PromptTemplate
		examples       []map[string]string
		selector       ExampleSelector
		prefix         string
		suffix         string
		input          map[string]any
		templateFormat TemplateFormat
		expected       string
	}{
		{
			name:           "go template sprig env call stays literal",
			examplePrompt:  goExamplePrompt,
			examples:       []map[string]string{{"question": `{{ env "PATH" }}`}},
			prefix:         "Examples:",
			suffix:         "Now: {{.input}}",
			input:          map[string]any{"input": "x"},
			templateFormat: TemplateFormatGoTemplate,
			expected:       "Examples:\nQ: {{ env \"PATH\" }}\nNow: x",
		},
		{
			name:           "go template input variable reference stays literal",
			examplePrompt:  goExamplePrompt,
			examples:       []map[string]string{{"question": "{{.topic}}"}},
			prefix:         "About {{.topic}}:",
			suffix:         "",
			input:          map[string]any{"topic": "animals"},
			templateFormat: TemplateFormatGoTemplate,
			expected:       "About animals:\nQ: {{.topic}}",
		},
		{
			name:           "go template unbalanced delimiters do not fail rendering",
			examplePrompt:  goExamplePrompt,
			examples:       []map[string]string{{"question": "what does {{ do?"}},
			prefix:         "",
			suffix:         "Now: {{.input}}",
			input:          map[string]any{"input": "x"},
			templateFormat: TemplateFormatGoTemplate,
			expected:       "Q: what does {{ do?\nNow: x",
		},
		{
			name:           "go template examples from selector stay literal",
			examplePrompt:  goExamplePrompt,
			selector:       staticExampleSelector{examples: []map[string]string{{"question": `{{ env "PATH" }}`}}},
			prefix:         "Examples:",
			suffix:         "Now: {{.input}}",
			input:          map[string]any{"input": "x"},
			templateFormat: TemplateFormatGoTemplate,
			expected:       "Examples:\nQ: {{ env \"PATH\" }}\nNow: x",
		},
		{
			name:           "jinja2 expression stays literal",
			examplePrompt:  jinja2ExamplePrompt,
			examples:       []map[string]string{{"question": "{{ 7*7 }}"}},
			prefix:         "Examples:",
			suffix:         "Now: {{ input }}",
			input:          map[string]any{"input": "x"},
			templateFormat: TemplateFormatJinja2,
			expected:       "Examples:\nQ: {{ 7*7 }}\nNow: x",
		},
		{
			name:           "fstring placeholder stays literal",
			examplePrompt:  fstringExamplePrompt,
			examples:       []map[string]string{{"question": "{input}"}},
			prefix:         "Examples:",
			suffix:         "Now: {input}",
			input:          map[string]any{"input": "x"},
			templateFormat: TemplateFormatFString,
			expected:       "Examples:\nQ: {input}\nNow: x",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p, err := NewFewShotPrompt(tc.examplePrompt, tc.examples, tc.selector, tc.prefix, tc.suffix,
				getMapKeys(tc.input), nil, "\n", tc.templateFormat, true)
			if err != nil {
				t.Fatalf("NewFewShotPrompt: %v", err)
			}
			got, err := p.Format(tc.input)
			if err != nil {
				t.Fatalf("Format: %v", err)
			}
			if diff := cmp.Diff(tc.expected, got); diff != "" {
				t.Errorf("unexpected prompt output (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFewShotPrompt_ZeroTemplateFormat(t *testing.T) {
	t.Parallel()

	// This is the FewShotPrompt example from the package documentation.
	p := &FewShotPrompt{
		ExamplePrompt: NewPromptTemplate(
			"Q: {{.question}}\nA: {{.answer}}",
			[]string{"question", "answer"},
		),
		Examples: []map[string]string{
			{"question": "What is 2+2?", "answer": "4"},
			{"question": "What is 3+3?", "answer": "6"},
		},
		ExampleSeparator: "\n\n",
		Suffix:           "Q: {{.question}}\nA:",
		InputVariables:   []string{"question"},
	}
	want := "Q: What is 2+2?\nA: 4\n\nQ: What is 3+3?\nA: 6\n\nQ: What is 4+4?\nA:"

	got, err := p.Format(map[string]any{"question": "What is 4+4?"})
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Format (-want +got):\n%s", diff)
	}

	pv, err := p.FormatPrompt(map[string]any{"question": "What is 4+4?"})
	if err != nil {
		t.Fatalf("FormatPrompt: %v", err)
	}
	if diff := cmp.Diff(want, pv.String()); diff != "" {
		t.Errorf("FormatPrompt (-want +got):\n%s", diff)
	}

	q, err := NewFewShotPrompt(p.ExamplePrompt, p.Examples, nil, "", p.Suffix,
		p.InputVariables, nil, p.ExampleSeparator, "", true)
	if err != nil {
		t.Fatalf("NewFewShotPrompt: %v", err)
	}
	got, err = q.Format(map[string]any{"question": "What is 4+4?"})
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("NewFewShotPrompt Format (-want +got):\n%s", diff)
	}
}

func TestFewShotPrompt_UnknownTemplateFormat(t *testing.T) {
	t.Parallel()

	p := &FewShotPrompt{
		ExamplePrompt:  NewPromptTemplate("Q: {{.question}}", []string{"question"}),
		Examples:       []map[string]string{{"question": "q"}},
		Suffix:         "Now: {{.input}}",
		TemplateFormat: "mustache",
	}
	_, err := p.Format(map[string]any{"input": "x"})
	if !errors.Is(err, ErrInvalidTemplateFormat) {
		t.Errorf("Format error = %v, want %v", err, ErrInvalidTemplateFormat)
	}
}

func TestNewFewShotPrompt_ValidatePrefixAndSuffix(t *testing.T) {
	t.Parallel()

	examplePrompt := NewPromptTemplate("Q: {{.question}}", []string{"question"})
	examples := []map[string]string{{"question": "q"}}

	testCases := []struct {
		name    string
		prefix  string
		suffix  string
		format  TemplateFormat
		wantErr string
	}{
		{
			// Joined, these form a valid {{if}}...{{end}} block, but each
			// is rendered on its own.
			name:    "go template action split across prefix and suffix",
			prefix:  "{{if .input}}Examples:",
			suffix:  "{{end}}Now: {{.input}}",
			format:  TemplateFormatGoTemplate,
			wantErr: "template validation failed: prefix: ",
		},
		{
			name:    "jinja2 block split across prefix and suffix",
			prefix:  "{% if input %}Examples:",
			suffix:  "{% endif %}Now: {{ input }}",
			format:  TemplateFormatJinja2,
			wantErr: "template validation failed: prefix: ",
		},
		{
			name:    "fstring placeholder split across prefix and suffix",
			prefix:  "Examples: {",
			suffix:  "input}",
			format:  TemplateFormatFString,
			wantErr: "template validation failed: prefix: ",
		},
		{
			name:    "invalid suffix",
			prefix:  "Examples:",
			suffix:  "Now: {{.missing}}",
			format:  TemplateFormatGoTemplate,
			wantErr: "template validation failed: suffix: ",
		},
		{
			name:   "valid prefix and suffix",
			prefix: "About {{.input}}:",
			suffix: "Now: {{.input}}",
			format: TemplateFormatGoTemplate,
		},
		{
			name:   "valid prefix and suffix with zero format",
			prefix: "About {{.input}}:",
			suffix: "Now: {{.input}}",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := NewFewShotPrompt(examplePrompt, examples, nil, tc.prefix, tc.suffix,
				[]string{"input"}, nil, "\n", tc.format, true)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("NewFewShotPrompt: %v", err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
				t.Fatalf("NewFewShotPrompt error = %v, want prefix %q", err, tc.wantErr)
			}
		})
	}
}

func TestFewShotPrompt_FormatPromptExampleDataLiteral(t *testing.T) {
	t.Setenv("HOME", "/home/fewshot-secret")

	examples := []map[string]string{
		{"question": "{{.x}}"},
		{"question": `{{env "HOME"}}`},
	}
	want := "Examples:\nQ: {{.x}}\nQ: {{env \"HOME\"}}\nNow: value"

	for _, tc := range []struct {
		name     string
		examples []map[string]string
		selector ExampleSelector
	}{
		{name: "examples", examples: examples},
		{name: "selector", selector: staticExampleSelector{examples: examples}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewFewShotPrompt(NewPromptTemplate("Q: {{.question}}", []string{"question"}),
				tc.examples, tc.selector, "Examples:", "Now: {{.x}}", []string{"x"}, nil, "\n",
				TemplateFormatGoTemplate, true)
			if err != nil {
				t.Fatalf("NewFewShotPrompt: %v", err)
			}
			pv, err := p.FormatPrompt(map[string]any{"x": "value"})
			if err != nil {
				t.Fatalf("FormatPrompt: %v", err)
			}
			got := pv.String()
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("FormatPrompt (-want +got):\n%s", diff)
			}
			if strings.Contains(got, "fewshot-secret") {
				t.Errorf("FormatPrompt output contains HOME value: %q", got)
			}
		})
	}
}
