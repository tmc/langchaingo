package documentloaders

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/documentloaders/internal/pdf"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/textsplitter"
)

func TestPDFLoader(t *testing.T) {
	ctx := context.Background()
	t.Parallel()

	page1Content := " A Simple PDF File  This is a small demonstration .pdf file -  " +
		"just for use in the Virtual Mechanics tutorials. More text. And more  text. And more " +
		"text. And more text. And more text.  And more text. And more text. And more text. " +
		"And more text. And more  text. And more text. Boring, zzzzz. And more text. And more " +
		"text. And  more text. And more text. And more text. And more text. And more text.  " +
		"And more text. And more text.  And more text. And more text. And more text. And more " +
		"text. And more  text. And more text. And more text. Even more. Continued on page 2 ..."

	page2Content := " Simple PDF File 2  ...continued from page 1. Yet more text. And more " +
		"text. And more text.  And more text. And more text. And more text. And more text. And more " +
		" text. Oh, how boring typing this stuff. But not as boring as watching  paint dry. And more " +
		"text. And more text. And more text. And more text.  Boring.  More, a little more text. " +
		"The end, and just as well. "

	expectedResults := []struct {
		content  string
		metadata map[string]any
	}{
		{content: page1Content, metadata: map[string]any{"page": 1, "total_pages": 2}},
		{content: page2Content, metadata: map[string]any{"page": 2, "total_pages": 2}},
	}

	t.Run("PDFLoad", func(t *testing.T) {
		t.Parallel()
		f, err := os.Open("./testdata/sample.pdf")
		require.NoError(t, err)
		defer f.Close()
		finfo, err := f.Stat()
		require.NoError(t, err)
		p := NewPDF(f, finfo.Size())
		docs, err := p.Load(ctx)
		require.NoError(t, err)

		assert.Len(t, docs, 2)

		for r := range expectedResults {
			assert.Equal(t, expectedResults[r].content, docs[r].PageContent)
			assert.Equal(t, expectedResults[r].metadata, docs[r].Metadata)
		}
	})

	t.Run("PDFLoadPassword", func(t *testing.T) {
		t.Parallel()
		f, err := os.Open("./testdata/sample_password.pdf")
		require.NoError(t, err)
		defer f.Close()
		finfo, err := f.Stat()
		require.NoError(t, err)
		p := NewPDF(f, finfo.Size(), WithPassword("password"))
		docs, err := p.Load(ctx)
		require.NoError(t, err)

		assert.Len(t, docs, 2)

		for r := range expectedResults {
			assert.Equal(t, expectedResults[r].content, docs[r].PageContent)
			assert.Equal(t, expectedResults[r].metadata, docs[r].Metadata)
		}
	})

	t.Run("PDFLoadPasswordWrong", func(t *testing.T) {
		t.Parallel()
		f, err := os.Open("./testdata/sample_password.pdf")
		require.NoError(t, err)
		defer f.Close()
		finfo, err := f.Stat()
		require.NoError(t, err)
		p := NewPDF(f, finfo.Size(), WithPassword("password1"))
		docs, err := p.Load(ctx)
		require.Errorf(t, err, pdf.ErrInvalidPassword.Error())

		assert.Empty(t, docs)
	})
}

func TestPDFTextSplit(t *testing.T) {
	ctx := context.Background()
	t.Parallel()
	page1_1Content := "A Simple PDF File  This is a small demonstration .pdf file -  " +
		"just for use in the Virtual Mechanics tutorials. More text. And more  text. And more " +
		"text. And more text. And more text.  And more text. And more text. And more text. And " +
		"more text. And more  text. And more text. Boring, zzzzz. And more"
	page1_2Content := "text. Boring, zzzzz. And more text. And more text. And  more text. And " +
		"more text. And more text. And more text. And more text.  And more text. And more text.  And " +
		"more text. And more text. And more text. And more text. And more  text. And more text. And " +
		"more text. Even more. Continued on page 2 ..."

	page2_1Content := "Simple PDF File 2  ...continued from page 1. Yet more text. And more text. " +
		"And more text.  And more text. And more text. And more text. And more text. And more  text. " +
		"Oh, how boring typing this stuff. But not as boring as watching  paint dry. And more text. " +
		"And more text. And more text. And more"
	page2_2Content := "text. And more text. And more text.  Boring.  More, a little more text. The end, and just as well."

	expectedResults := []struct {
		content  string
		metadata map[string]any
	}{
		{content: page1_1Content, metadata: map[string]any{"page": 1, "total_pages": 2}},
		{content: page1_2Content, metadata: map[string]any{"page": 1, "total_pages": 2}},
		{content: page2_1Content, metadata: map[string]any{"page": 2, "total_pages": 2}},
		{content: page2_2Content, metadata: map[string]any{"page": 2, "total_pages": 2}},
	}

	t.Run("PDFTextSplit", func(t *testing.T) {
		t.Parallel()
		f, err := os.Open("./testdata/sample.pdf")
		require.NoError(t, err)
		defer f.Close()
		finfo, err := f.Stat()
		require.NoError(t, err)
		p := NewPDF(f, finfo.Size())
		split := textsplitter.NewRecursiveCharacter()
		split.ChunkSize = 300
		split.ChunkOverlap = 30
		docs, err := p.LoadAndSplit(ctx, split)
		require.NoError(t, err)

		assert.Len(t, docs, 4)

		for r := range expectedResults {
			assert.Equal(t, expectedResults[r].content, docs[r].PageContent)
			assert.Equal(t, expectedResults[r].metadata, docs[r].Metadata)
		}
	})
}

// pdfWithObjects returns a PDF holding objs as objects 1, 2, and so on,
// with a cross-reference table and the given trailer dictionary entries.
func pdfWithObjects(objs []string, trailer string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, body := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d%s>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailer, xref)
	return b.Bytes()
}

func TestPDFPageLocalFonts(t *testing.T) {
	t.Parallel()

	// Both pages use /F1 to show "Café", each in its own encoding.
	textStream := func(encoded string) string {
		content := fmt.Sprintf("BT /F1 12 Tf 20 100 Td <%x> Tj ET", encoded)
		return fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content)
	}
	data := pdfWithObjects([]string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]/MediaBox[0 0 200 200]>>",
		"<</Type/Page/Parent 2 0 R/Resources<</Font<</F1 5 0 R>>>>/Contents 7 0 R>>",
		"<</Type/Page/Parent 2 0 R/Resources<</Font<</F1 6 0 R>>>>/Contents 8 0 R>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/MacRomanEncoding>>",
		textStream("Caf\xe9"),
		textStream("Caf\x8e"),
	}, "/Root 1 0 R")

	t.Run("Load", func(t *testing.T) {
		docs, err := NewPDF(bytes.NewReader(data), int64(len(data))).Load(t.Context())
		require.NoError(t, err)
		require.Len(t, docs, 2)
		for i, doc := range docs {
			assert.Equalf(t, "Café", doc.PageContent, "page %d", i+1)
		}
	})

	t.Run("GetPlainText", func(t *testing.T) {
		r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
		require.NoError(t, err)
		text, err := r.GetPlainText()
		require.NoError(t, err)
		content, err := io.ReadAll(text)
		require.NoError(t, err)
		assert.Equal(t, "CaféCafé", string(content))
	})
}

func TestPDFLoadMalformed(t *testing.T) {
	tests := []struct {
		name    string
		pdf     []byte
		wantErr string
	}{
		{
			// An unchecked xref stream /Size made the parser
			// allocate without bound, a fatal error.
			name: "xref stream Size",
			pdf: []byte("%PDF-1.7\n1 0 obj\n<</Type/XRef/Size 4000000000000/W[1 1 1]/Length 0>>\n" +
				"stream\n\nendstream\nendobj\nstartxref\n9\n%%EOF\n"),
			wantErr: "xref stream Size",
		},
		{
			name: "page count",
			pdf: pdfWithObjects([]string{
				"<</Type/Catalog/Pages 2 0 R>>",
				"<</Type/Pages/Count 1099511627776/Kids[]>>",
			}, "/Root 1 0 R"),
			wantErr: "PDF has 1099511627776 pages, more than 16384",
		},
		{
			name: "page count just past limit",
			pdf: pdfWithObjects([]string{
				"<</Type/Catalog/Pages 2 0 R>>",
				fmt.Sprintf("<</Type/Pages/Count %d/Kids[]>>", defaultPDFLimits.pages+1),
			}, "/Root 1 0 R"),
			wantErr: fmt.Sprintf("more than %d", defaultPDFLimits.pages),
		},
		{
			// Page used to scan the Kids again, returning the same
			// page for each page number past the end.
			name: "page count larger than Kids",
			pdf: pdfWithObjects([]string{
				"<</Type/Catalog/Pages 2 0 R>>",
				"<</Type/Pages/Count 3/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/Contents 4 0 R>>",
				"<</Length 13>>\nstream\nBT (hi) Tj ET\nendstream",
			}, "/Root 1 0 R"),
			wantErr: "page 2 of 3 not found",
		},
		{
			name: "page tree cycle",
			pdf: pdfWithObjects([]string{
				"<</Type/Catalog/Pages 2 0 R>>",
				"<</Type/Pages/Count 1/Kids[2 0 R]>>",
			}, "/Root 1 0 R"),
			wantErr: "page 1 of 1 not found",
		},
		{
			// The parser panics on finding object 9 where the xref
			// table says object 2 is.
			name: "object not where xref says",
			pdf: bytes.Replace(pdfWithObjects([]string{
				"<</Type/Catalog/Pages 2 0 R>>",
				"<</Type/Pages/Count 1/Kids[]>>",
			}, "/Root 1 0 R"), []byte("2 0 obj"), []byte("9 0 obj"), 1),
			wantErr: "malformed PDF: loading {2 0}: found {9 0}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var docs []schema.Document
			var err error
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			docs, err = NewPDF(bytes.NewReader(tt.pdf), int64(len(tt.pdf))).Load(context.Background())
			runtime.ReadMemStats(&after)
			if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
				t.Errorf("Load allocated %d bytes, want at most %d", n, 64<<20)
			}
			require.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, docs)
		})
	}
}

func TestPDFLoadCanceled(t *testing.T) {
	f, err := os.Open("./testdata/sample.pdf")
	require.NoError(t, err)
	defer f.Close()
	finfo, err := f.Stat()
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	docs, err := NewPDF(f, finfo.Size()).Load(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, docs)
}

// sharedContentsPDF returns a PDF with n pages, all of which show the
// same text from one content stream.
func sharedContentsPDF(n int, text string) []byte {
	kids := strings.Repeat("3 0 R ", n)
	contents := fmt.Sprintf("BT (%s) Tj ET", text)
	return pdfWithObjects([]string{
		"<</Type/Catalog/Pages 2 0 R>>",
		fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]>>", n, kids),
		"<</Type/Page/Parent 2 0 R/Contents 4 0 R>>",
		fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(contents), contents),
	}, "/Root 1 0 R")
}

func TestPDFLoadLimits(t *testing.T) {
	limits := pdfLimits{pages: 4, textBytes: 10}
	tests := []struct {
		name    string
		pdf     []byte
		pages   int    // pages loaded if wantErr is empty
		wantErr string // empty if load should succeed
	}{
		{name: "within limits", pdf: sharedContentsPDF(2, "hello"), pages: 2},
		{name: "pages at limit", pdf: sharedContentsPDF(4, "hi"), pages: 4},
		{name: "too many pages", pdf: sharedContentsPDF(5, "hi"), wantErr: "PDF has 5 pages, more than 4"},
		{name: "page text too long", pdf: sharedContentsPDF(1, "hello world"), wantErr: "PDF text longer than 10 bytes"},
		{
			// Each page is within the limit, but all of them are not.
			name:    "total text too long",
			pdf:     sharedContentsPDF(3, "hello"),
			wantErr: "PDF text longer than 10 bytes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewPDF(bytes.NewReader(tt.pdf), int64(len(tt.pdf)))
			docs, err := p.load(context.Background(), limits)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Empty(t, docs)
				return
			}
			require.NoError(t, err)
			assert.Len(t, docs, tt.pages)
		})
	}
}

func FuzzLoad(f *testing.F) {
	for _, name := range []string{"testdata/sample.pdf", "testdata/sample_password.pdf"} {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add(sharedContentsPDF(2, "hello"))
	const contents = "BT /F1 12 Tf (hi) Tj T* ET"
	f.Add(pdfWithObjects([]string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/Resources<</Font<</F1 5 0 R>>>>/Contents 4 0 R>>",
		fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(contents), contents),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>",
	}, "/Root 1 0 R"))
	f.Fuzz(func(t *testing.T, data []byte) {
		docs, err := NewPDF(bytes.NewReader(data), int64(len(data))).Load(context.Background())
		if err != nil && len(docs) != 0 {
			t.Fatalf("Load returned %d documents and error %v", len(docs), err)
		}
	})
}
