package sanitization_test

import (
	"strings"
	"testing"
	"text/template"

	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/prompts/internal/sanitization"
)

func TestValidateAndSanitizePropagatesNestedErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input map[string]any
	}{
		{
			name: "nested map invalid key",
			input: map[string]any{
				"profile": map[string]any{"123bad": "<script>alert(1)</script>"},
			},
		},
		{
			name: "deeply nested map invalid key",
			input: map[string]any{
				"outer": map[string]any{
					"inner": map[string]any{"bad key!": "value"},
				},
			},
		},
		{
			name: "map inside slice invalid key",
			input: map[string]any{
				"items": []any{
					map[string]any{"ok": "fine"},
					map[string]any{"": "empty key"},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := sanitization.ValidateAndSanitize(tc.input)
			require.Error(t, err, "nested invalid variable names must not be silently dropped")
			require.Nil(t, got)
		})
	}
}

func TestValidateAndSanitizeEscapesMapStringString(t *testing.T) {
	t.Parallel()

	input := map[string]any{
		"labels": map[string]string{
			"role":         "<script>alert('xss')</script>",
			"content-type": "text/html; charset=utf-8",
		},
	}

	got, err := sanitization.ValidateAndSanitize(input)
	require.NoError(t, err)

	labels, ok := got["labels"].(map[string]string)
	require.True(t, ok, "map[string]string type should be preserved")
	require.NotContains(t, labels["role"], "<script>")
	require.Contains(t, labels["role"], "&lt;script&gt;")
	require.Equal(t, "text/html; charset=utf-8", labels["content-type"])

	tmpl := template.Must(template.New("t").Parse(`{{ index .labels "role" }}`))
	var sb strings.Builder
	require.NoError(t, tmpl.Execute(&sb, got))
	require.Equal(t, labels["role"], sb.String())
}

func TestValidateAndSanitizeUnicodeIdentifiers(t *testing.T) {
	t.Parallel()

	input := map[string]any{
		"变量":      "<b>值</b>",
		"ユーザー":    "hello",
		"_名前.名前2": "nested",
	}

	got, err := sanitization.ValidateAndSanitize(input)
	require.NoError(t, err, "Unicode letters are valid Go/Jinja identifiers")
	require.Equal(t, "&lt;b&gt;值&lt;/b&gt;", got["变量"])
	require.Equal(t, "hello", got["ユーザー"])
	require.Equal(t, "nested", got["_名前.名前2"])

	for _, bad := range []string{"123变量", "变量-名", "空\x00格", "变量..名", ".变量"} {
		_, err := sanitization.ValidateAndSanitize(map[string]any{bad: "x"})
		require.Errorf(t, err, "invalid identifier %q must still be rejected", bad)
	}
}
