package prompts

import (
	"testing"
	"testing/fstest"
)

// TestJinja2UnsafeFiltersBlocked verifies that gonja built-in filters which
// bypass the template loader to read the host filesystem or panic are disabled.
func TestJinja2UnsafeFiltersBlocked(t *testing.T) {
	t.Parallel()

	blocked := []struct {
		name     string
		template string
	}{
		{"FileFilter", `{{ "/etc/passwd" | file }}`},
		{"FilesetFilter", `{{ "/*" | fileset }}`},
		{"FilesetFilterRelative", `{{ "*" | fileset }}`},
		{"PanicFilter", `{{ "boom" | panic }}`},
	}

	for _, tc := range blocked {
		t.Run("RenderTemplate/"+tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := RenderTemplate(tc.template, TemplateFormatJinja2, map[string]any{})
			if err == nil {
				t.Fatalf("expected error for template %q, got output %q", tc.template, out)
			}
		})

		t.Run("RenderTemplateFS/"+tc.name, func(t *testing.T) {
			t.Parallel()
			fsys := &fstest.MapFS{
				"test.j2": &fstest.MapFile{Data: []byte(tc.template)},
			}
			out, err := RenderTemplateFS(fsys, "test.j2", TemplateFormatJinja2, map[string]any{})
			if err == nil {
				t.Fatalf("expected error for FS template %q, got output %q", tc.template, out)
			}
		})
	}

	t.Run("SafeFiltersStillWork", func(t *testing.T) {
		t.Parallel()
		got, err := RenderTemplate(
			`{{ name | trim | upper }}`,
			TemplateFormatJinja2,
			map[string]any{"name": "  alice  "},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "ALICE" {
			t.Errorf("got %q, want %q", got, "ALICE")
		}
	})
}
