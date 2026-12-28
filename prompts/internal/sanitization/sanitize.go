package sanitization

import (
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidateAndSanitize validates and sanitizes template data internally.
// This is the only function exposed to the templates package.
func ValidateAndSanitize(data map[string]any) (map[string]any, error) {
	sanitized := make(map[string]any)

	for key, value := range data {
		// Validate key names
		if !isValidVariableName(key) {
			return nil, &ValidationError{Key: key, Message: "invalid variable name"}
		}

		// Sanitize value
		clean, err := sanitizeValue(value)
		if err != nil {
			return nil, err
		}
		sanitized[key] = clean
	}

	return sanitized, nil
}

// ValidationError represents a validation failure.
type ValidationError struct {
	Key     string
	Message string
}

func (e *ValidationError) Error() string {
	return "template validation failure: " + e.Message + ": " + e.Key
}

// sanitizeValue recursively sanitizes values.
func sanitizeValue(value any) (any, error) {
	switch v := value.(type) {
	case string:
		return sanitizeString(v), nil
	case []string:
		sanitized := make([]string, len(v))
		for i, s := range v {
			sanitized[i] = sanitizeString(s)
		}
		return sanitized, nil
	case map[string]string:
		sanitized := make(map[string]string, len(v))
		for k, s := range v {
			sanitized[k] = sanitizeString(s)
		}
		return sanitized, nil
	case []any:
		sanitized := make([]any, len(v))
		for i, item := range v {
			clean, err := sanitizeValue(item)
			if err != nil {
				return nil, err
			}
			sanitized[i] = clean
		}
		return sanitized, nil
	case map[string]any:
		result, err := ValidateAndSanitize(v)
		if err != nil {
			return nil, err
		}
		return result, nil
	default:
		// For other types (numbers, bools, etc.), return as-is
		return value, nil
	}
}

// sanitizeString applies string-specific sanitization.
func sanitizeString(s string) string {
	// HTML escape for safety
	return html.EscapeString(s)
}

// isValidVariableName checks if a variable name is safe to use in templates.
func isValidVariableName(name string) bool {
	if name == "" {
		return false
	}

	// Reject names with null bytes
	if strings.Contains(name, "\x00") {
		return false
	}

	// Support dotted notation by validating each part
	parts := strings.Split(name, ".")
	for _, part := range parts {
		if !isValidIdentifier(part) {
			return false
		}
	}

	return true
}

// isValidIdentifier checks if a single identifier is valid.
// We only enforce minimal validation - the template engine handles its own syntax.
func isValidIdentifier(name string) bool {
	if name == "" {
		return false
	}

	// Must start with letter or underscore
	r, size := utf8.DecodeRuneInString(name)
	if !unicode.IsLetter(r) && r != '_' {
		return false
	}

	// Rest must be alphanumeric or underscore
	for _, r := range name[size:] {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}

	return true
}
