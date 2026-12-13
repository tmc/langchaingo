package prompts

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/tmc/langchaingo/llms"
)

var (
	// ErrNoExample is returned when none of the Examples and ExampleSelector are provided.
	ErrNoExample = errors.New("no example is provided")
	// ErrExamplesAndExampleSelectorProvided is returned when there are no Examples and ExampleSelector.
	ErrExamplesAndExampleSelectorProvided = errors.New("only one of 'Examples' and 'example_selector' should be" +
		" provided")
)

// FewShotPrompt contains fields for a few-shot prompt.
type FewShotPrompt struct {
	// Examples to format into the prompt. Either this or ExamplePrompt should be provided.
	Examples []map[string]string
	// ExampleSelector to choose the examples to format into the prompt. Either this or Examples should be provided.
	ExampleSelector ExampleSelector
	// ExamplePrompt is used to format an individual example.
	ExamplePrompt PromptTemplate
	// A prompt template string to put before the examples.
	Prefix string
	// A prompt template string to put after the examples.
	Suffix string
	// A list of the names of the variables the prompt template expects.
	InputVariables []string
	// Represents a map of variable names to values or functions that return values. If the value is a function, it will
	// be called when the prompt template is rendered.
	PartialVariables map[string]any
	// String separator used to join the prefix, the examples, and suffix.
	ExampleSeparator string
	// TemplateFormat is the syntax of Prefix and Suffix. The zero value means
	// [TemplateFormatGoTemplate]. ExamplePrompt uses its own TemplateFormat.
	TemplateFormat TemplateFormat
	// Whether to try validating the template.
	ValidateTemplate bool
}

// NewFewShotPrompt creates a new few-shot prompt with the given input. It returns error if there is no example, both
// examples and exampleSelector are provided, or, when validateTemplate is true, CheckValidTemplate returns an error
// for prefix or suffix. Prefix and suffix are validated separately because they are rendered separately.
func NewFewShotPrompt(examplePrompt PromptTemplate, examples []map[string]string, exampleSelector ExampleSelector,
	prefix string, suffix string, input []string, partialInput map[string]interface{},
	exampleSeparator string, templateFormat TemplateFormat, validateTemplate bool,
) (*FewShotPrompt, error) {
	err := validateExamples(examples, exampleSelector)
	if err != nil {
		return nil, err
	}
	prompt := &FewShotPrompt{
		ExamplePrompt:    examplePrompt,
		Prefix:           prefix,
		Suffix:           suffix,
		InputVariables:   input,
		PartialVariables: partialInput,
		Examples:         examples,
		ExampleSelector:  exampleSelector,
		ExampleSeparator: "\n\n",
		TemplateFormat:   templateFormat,
		ValidateTemplate: validateTemplate,
	}
	if exampleSeparator != "" {
		prompt.ExampleSeparator = exampleSeparator
	}

	if prompt.ValidateTemplate {
		vars := append(slices.Clip(input), getMapKeys(partialInput)...)
		if err := CheckValidTemplate(prompt.Prefix, prompt.templateFormat(), vars); err != nil {
			return nil, fmt.Errorf("template validation failed: prefix: %w", err)
		}
		if err := CheckValidTemplate(prompt.Suffix, prompt.templateFormat(), vars); err != nil {
			return nil, fmt.Errorf("template validation failed: suffix: %w", err)
		}
	}
	return prompt, nil
}

// validateExamples validates the provided example and exampleSelector. One of them must be provided only.
func validateExamples(examples []map[string]string, exampleSelector ExampleSelector) error {
	if examples != nil && exampleSelector != nil {
		return ErrExamplesAndExampleSelectorProvided
	} else if examples == nil && exampleSelector == nil {
		return ErrNoExample
	}
	return nil
}

// getExamples returns the provided examples or returns error when there is no example.
func (p *FewShotPrompt) getExamples(input map[string]string) ([]map[string]string, error) {
	switch {
	case p.Examples != nil:
		return p.Examples, nil
	case p.ExampleSelector != nil:
		return p.ExampleSelector.SelectExamples(input), nil
	default:
		return nil, ErrNoExample
	}
}

// Format assembles and formats the pieces of the prompt with the given input values and partial values.
func (p *FewShotPrompt) Format(values map[string]interface{}) (string, error) {
	resolvedValues, err := resolvePartialValues(p.PartialVariables, values)
	if err != nil {
		return "", fmt.Errorf("resolving partial values: %w", err)
	}
	stringResolvedValues := map[string]string{}
	for k, v := range resolvedValues {
		strVal, ok := v.(string)
		if !ok {
			strVal2, ok := v.(StringPromptValue)
			if !ok {
				return "", fmt.Errorf("%w: variable %q has type %T, expected string or StringPromptValue", ErrInvalidPartialVariableType, k, v)
			}
			strVal = strVal2.String()
		}
		stringResolvedValues[k] = strVal
	}
	examples, err := p.getExamples(stringResolvedValues)
	if err != nil {
		return "", fmt.Errorf("getting examples: %w", err)
	}
	exampleStrings := make([]string, len(examples))

	var errs []error
	for i, example := range examples {
		exampleMap := make(map[string]interface{})
		for k, v := range example {
			exampleMap[k] = v
		}

		res, err := p.ExamplePrompt.Format(exampleMap)
		if err != nil {
			errs = append(errs, fmt.Errorf("formatting example %d: %w", i, err))
			continue
		}
		exampleStrings[i] = res
	}

	if len(errs) > 0 {
		return "", fmt.Errorf("formatting examples: %w", errors.Join(errs...))
	}

	// Render prefix and suffix as templates, but never re-parse the already
	// rendered examples: their content is data and may be attacker-controlled.
	prefix, suffix := p.Prefix, p.Suffix
	if prefix != "" {
		if prefix, err = RenderTemplate(prefix, p.templateFormat(), resolvedValues); err != nil {
			return "", fmt.Errorf("rendering prefix: %w", err)
		}
	}
	if suffix != "" {
		if suffix, err = RenderTemplate(suffix, p.templateFormat(), resolvedValues); err != nil {
			return "", fmt.Errorf("rendering suffix: %w", err)
		}
	}
	rendered := *p
	rendered.Prefix, rendered.Suffix = prefix, suffix
	return rendered.AssemblePieces(exampleStrings), nil
}

// templateFormat returns p.TemplateFormat, or [TemplateFormatGoTemplate]
// if it is unset.
func (p *FewShotPrompt) templateFormat() TemplateFormat {
	if p.TemplateFormat == "" {
		return TemplateFormatGoTemplate
	}
	return p.TemplateFormat
}

// AssemblePieces assembles the pieces of the few-shot prompt.
func (p *FewShotPrompt) AssemblePieces(exampleStrings []string) string {
	const additionalCapacity = 2
	pieces := make([]string, 0, len(exampleStrings)+additionalCapacity)
	if p.Prefix != "" {
		pieces = append(pieces, p.Prefix)
	}

	for _, elem := range exampleStrings {
		if elem != "" {
			pieces = append(pieces, elem)
		}
	}

	if p.Suffix != "" {
		pieces = append(pieces, p.Suffix)
	}

	return strings.Join(pieces, p.ExampleSeparator)
}

// getMapKeys returns the keys of the provided map.
func getMapKeys(inputMap map[string]any) []string {
	keys := make([]string, 0, len(inputMap))
	for k := range inputMap {
		keys = append(keys, k)
	}
	return keys
}

func (p *FewShotPrompt) FormatPrompt(values map[string]any) (llms.PromptValue, error) {
	f, err := p.Format(values)
	if err != nil {
		return nil, err
	}

	return StringPromptValue(f), nil
}

func (p *FewShotPrompt) GetInputVariables() []string {
	return p.InputVariables
}
