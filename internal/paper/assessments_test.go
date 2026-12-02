package paper

import (
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
)

func TestCutToTokensCutsAtALineWithinTheBudget(t *testing.T) {
	s := strings.Repeat("Some words of the text here.\n", 1000)
	if got, cut := cutToTokens(s, 1_000_000); cut || got != s {
		t.Error("a text within the budget was cut")
	}
	got, cut := cutToTokens(s, 500)
	if !cut || assistant.EstimateTokens(got) > 500 || !strings.HasSuffix(got, "here.") {
		t.Errorf("cut %v to %d tokens, ending %q", cut, assistant.EstimateTokens(got), got[len(got)-10:])
	}
	if got, _ := cutToTokens(strings.Repeat("中文", 1000), 101); !strings.HasPrefix(strings.Repeat("中文", 1000), got) || len([]rune(got)) > 101 {
		t.Errorf("cut %d runes", len([]rune(got)))
	}
}
