// Package tinyfish provides tools backed by the TinyFish Search and Fetch APIs.
//
// Search returns ranked web results (title, URL, snippet and date when known).
// Fetch reads one or more URLs, rendering JavaScript when needed, and returns
// the page text as Markdown.
//
// Both tools read the API key from TINYFISH_API_KEY unless WithAPIKey is set.
// Get a key at https://agent.tinyfish.ai/api-keys.
//
// Example usage:
//
//	search, err := tinyfish.NewSearch()
//	if err != nil {
//		return err
//	}
//	fetch, err := tinyfish.NewFetch()
//	if err != nil {
//		return err
//	}
//	agentTools := []tools.Tool{search, fetch}
package tinyfish
