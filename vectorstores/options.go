package vectorstores

import (
	"context"

	"github.com/tmc/langchaingo/embeddings"
	"github.com/tmc/langchaingo/schema"
)

// Option is a function that configures an Options.
type Option func(*Options)

// Options is a set of options for similarity search and add documents.
type Options struct {
	NameSpace      string
	ScoreThreshold float32
	Filters        any
	Embedder       embeddings.Embedder
	Deduplicater   func(context.Context, schema.Document) bool
}

// WithNameSpace returns an Option for setting the name space.
func WithNameSpace(nameSpace string) Option {
	return func(o *Options) {
		o.NameSpace = nameSpace
	}
}

func WithScoreThreshold(scoreThreshold float32) Option {
	return func(o *Options) {
		o.ScoreThreshold = scoreThreshold
	}
}

// WithFilters limits search results using provider-specific filters.
//
// Cloud SQL and AlloyDB accept a map[string]any of equality conditions.
// All entries must match. Values may be strings, booleans, integers or
// finite floating-point numbers. Configured metadata columns take precedence
// over literal top-level JSON keys. With JSON storage disabled, all keys
// must name configured metadata columns. A nil filter, an empty map and
// a blank string all leave the search unfiltered.
//
// These two providers also accept a trusted SQL predicate without WHERE.
// They use the string verbatim. Never build it from user input or model
// output. Use the map form for externally supplied values.
func WithFilters(filters any) Option {
	return func(o *Options) {
		o.Filters = filters
	}
}

// WithEmbedder returns an Option for setting the embedder that could be used when
// adding documents or doing similarity search (instead the embedder from the Store context)
// this is useful when we are using multiple LLMs with single vectorstore.
func WithEmbedder(embedder embeddings.Embedder) Option {
	return func(o *Options) {
		o.Embedder = embedder
	}
}

// WithDeduplicater returns an Option for setting the deduplicater that could be used
// when adding documents. This is useful to prevent wasting time on creating an embedding
// when one already exists.
func WithDeduplicater(fn func(ctx context.Context, doc schema.Document) bool) Option {
	return func(o *Options) {
		o.Deduplicater = fn
	}
}
