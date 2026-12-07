package documentloaders

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHTMLLoader(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	file, err := os.Open("./testdata/test.html")
	require.NoError(t, err)

	loader := NewHTML(file)

	docs, err := loader.Load(ctx)
	require.NoError(t, err)
	require.Len(t, docs, 1)

	content := docs[0].PageContent
	expected := []string{
		"The content",
		"goes here",
		"and here",
	}
	notexpected := []string{
		"console.log(",
		"<title>langchaingo html example",
		"</title>",
		"<footer>",
		"XSS1",
		"onmouseover",
	}

	assert.Contains(t, content, expected[0])
	assert.Contains(t, content, expected[1])
	assert.Contains(t, content, expected[2])
	assert.NotContains(t, content, notexpected[0])
	assert.NotContains(t, content, notexpected[1])
	assert.NotContains(t, content, notexpected[2])
	assert.NotContains(t, content, notexpected[3])
	assert.NotContains(t, content, notexpected[4])
	assert.NotContains(t, content, notexpected[5])

	expectedMetadata := map[string]any{}
	assert.Equal(t, expectedMetadata, docs[0].Metadata)
}

func TestHTMLLoaderPreservesVisibleText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, html, want string
	}{
		{"entities", "<p>Tom &amp; Jerry: 1 &lt; 2</p>", "Tom & Jerry: 1 < 2"},
		{"literal markup", "<pre>&lt;em&gt;literal&lt;/em&gt;</pre>", "<em>literal</em>"},
		{"literal custom tag", "<pre>&lt;widget&gt;literal&lt;/widget&gt;</pre>", "<widget>literal</widget>"},
		{"plain text", "<p>plain <b>text</b></p>", "plain text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, err := NewHTML(strings.NewReader(tc.html)).Load(context.Background())
			require.NoError(t, err)
			require.Len(t, docs, 1)
			assert.Equal(t, tc.want, docs[0].PageContent)
		})
	}
}

func TestHTMLLoaderReaderError(t *testing.T) {
	t.Parallel()
	_, err := NewHTML(iotest.ErrReader(io.ErrUnexpectedEOF)).Load(context.Background())
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}
