package textsplitter

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMarkdownSecondarySplitterError(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"A long paragraph that needs to be split into smaller pieces.",
		"> A long quoted paragraph that needs to be split into smaller pieces.",
		"- A long list entry that needs to be split into smaller pieces.",
	} {
		t.Run(text, func(t *testing.T) {
			splitter := NewMarkdownTextSplitter(WithChunkSize(10), WithChunkOverlap(0),
				WithSecondSplitter(NewTokenSplitter(WithEncodingName("invalid-encoding"))))
			chunks, err := splitter.SplitText(text)
			require.ErrorContains(t, err, "invalid-encoding")
			require.Nil(t, chunks)
		})
	}
	t.Run("short paragraph does not require secondary splitting", func(t *testing.T) {
		splitter := NewMarkdownTextSplitter(WithChunkSize(10), WithChunkOverlap(0),
			WithSecondSplitter(NewTokenSplitter(WithEncodingName("invalid-encoding"))))
		chunks, err := splitter.SplitText("short")
		require.NoError(t, err)
		require.Equal(t, []string{"short"}, chunks)
	})
}
