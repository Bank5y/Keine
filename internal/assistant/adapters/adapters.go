// Package adapters picks the model adapter (ADR 0008) of an endpoint by
// its interface format, for the server and keine-eval alike.
package adapters

import (
	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/assistant/anthropic"
	"github.com/Bank5y/keine/internal/assistant/openai"
	"github.com/Bank5y/keine/internal/assistant/responses"
)

// For is the adapter of an endpoint's interface format.
func For(e assistant.Endpoint) assistant.Adapter {
	switch e.Format {
	case assistant.FormatAnthropic:
		return anthropic.New(e)
	case assistant.FormatOpenAIResponses:
		return responses.New(e)
	default:
		return openai.New(e)
	}
}
