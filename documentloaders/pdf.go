package documentloaders

import (
	"context"
	"fmt"
	"io"

	"github.com/tmc/langchaingo/documentloaders/internal/pdf"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/textsplitter"
)

// PDF loads text data from an io.Reader.
type PDF struct {
	r        io.ReaderAt
	s        int64
	password string
}

var _ Loader = PDF{}

// PDFOptions are options for the PDF loader.
type PDFOptions func(pdf *PDF)

// WithPassword sets the password for the PDF.
func WithPassword(password string) PDFOptions {
	return func(pdf *PDF) {
		pdf.password = password
	}
}

// NewPDF creates a new text loader with an io.Reader.
func NewPDF(r io.ReaderAt, size int64, opts ...PDFOptions) PDF {
	pdf := PDF{
		r: r,
		s: size,
	}
	for _, opt := range opts {
		opt(&pdf)
	}
	return pdf
}

// getPassword returns the password for the PDF
// it than clears the password on the struct, so it can't be used again
// if the password is cleared and tried to be used again it will fail.
func (p *PDF) getPassword() string {
	pass := p.password
	p.password = ""
	return pass
}

// Load reads from the io.Reader for the PDF data and returns the documents with the data and with
// metadata attached of the page number and total number of pages of the PDF.
func (p PDF) Load(ctx context.Context) (_ []schema.Document, err error) {
	// The PDF parser reports malformed input by panicking.
	defer func() {
		if e := recover(); e != nil {
			err = fmt.Errorf("malformed PDF: %v", e)
		}
	}()

	var reader *pdf.Reader

	if p.password != "" {
		reader, err = pdf.NewReaderEncrypted(p.r, p.s, p.getPassword)
		if err != nil {
			return nil, err
		}
	} else {
		reader, err = pdf.NewReader(p.r, p.s)
		if err != nil {
			return nil, err
		}
	}

	numPages := reader.NumPage()

	docs := []schema.Document{}

	// fonts to be used when getting plain text from pages
	fonts := make(map[string]*pdf.Font)
	for i := 1; i < numPages+1; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := reader.Page(i)
		// The page count is declared by the file, so it may name
		// pages that are not there.
		if p.V.IsNull() {
			return nil, fmt.Errorf("malformed PDF: page %d of %d not found", i, numPages)
		}
		// add fonts to map
		for _, name := range p.Fonts() {
			// only add the font if we don't already have it
			if _, ok := fonts[name]; !ok {
				f := p.Font(name)
				fonts[name] = &f
			}
		}
		text, err := p.GetPlainText(fonts)
		if err != nil {
			return nil, err
		}

		// add the document to the doc list
		docs = append(docs, schema.Document{
			PageContent: text,
			Metadata: map[string]any{
				"page":        i,
				"total_pages": numPages,
			},
		})
	}

	return docs, nil
}

// LoadAndSplit reads pdf data from the io.Reader and splits it into multiple
// documents using a text splitter.
func (p PDF) LoadAndSplit(ctx context.Context, splitter textsplitter.TextSplitter) ([]schema.Document, error) {
	docs, err := p.Load(ctx)
	if err != nil {
		return nil, err
	}

	return textsplitter.SplitDocuments(splitter, docs)
}
