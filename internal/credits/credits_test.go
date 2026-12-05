package credits_test

import (
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/credits"
)

func TestEstimateCountsSearchesOnlyWhenWebEnabled(t *testing.T) {
	rates := assistant.Rates{Input: 2, CacheRead: 0.2, CacheWrite: 2, Output: 8, Search: 1}
	base := assistant.Turn{Rates: rates}
	withToolWeb := assistant.Turn{Rates: rates, Web: &assistant.WebRoute{}}
	withProviderWeb := assistant.Turn{Rates: rates, ProviderWeb: true}

	off := credits.Estimate(1000, base)
	onTool := credits.Estimate(1000, withToolWeb)
	onProvider := credits.Estimate(1000, withProviderWeb)

	if onTool-off < 1.999999 || onTool-off > 2.000001 {
		t.Fatalf("expected tool web estimate to add 2 searches (2.0 credits), got off=%v onTool=%v", off, onTool)
	}
	if onProvider-off < 1.999999 || onProvider-off > 2.000001 {
		t.Fatalf("expected provider web estimate to add 2 searches (2.0 credits), got off=%v onProvider=%v", off, onProvider)
	}
}
