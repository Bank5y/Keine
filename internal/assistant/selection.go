package assistant

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"

	"github.com/Bank5y/keine/internal/dict"
	"github.com/Bank5y/keine/internal/lookup"
)

// Selection translation (#258) on the AI path (#277): a word or phrase
// explained as a dictionary would, in the light of its sentence (a proper
// noun told as one), and a sentence translated; one call each, no tools,
// no web.

//go:embed prompts/selection_translation.md
var selectionTranslationSystem string

//go:embed prompts/selection_explanation.md
var selectionExplanationSystem string

var (
	SelectionTranslationPrompt = Prompt{Version: "selection-translation-1", System: strings.TrimSpace(selectionTranslationSystem)}
	SelectionExplanationPrompt = Prompt{Version: "selection-explanation-1", System: strings.TrimSpace(selectionExplanationSystem)}
)

// SelectionInput is a selection of a paper and the sentence it is in.
type SelectionInput struct {
	PaperTitle string
	Text       string
	Sentence   string
}

// Messages is the request of a selection's call on the prompt.
func (in SelectionInput) Messages(p Prompt) []Message {
	var b strings.Builder
	b.WriteString(headPaperInfo + "\n论文：" + in.PaperTitle)
	b.WriteString("\n\n## 选中的文字\n" + in.Text)
	if s := strings.TrimSpace(in.Sentence); s != "" && s != strings.TrimSpace(in.Text) {
		b.WriteString("\n\n## 所在的句子\n" + s)
	}
	return []Message{{Role: RoleSystem, Content: p.System}, {Role: RoleUser, Content: b.String()}}
}

// plainCall is one call on the turn's model with no tools and no web: its
// reply, trimmed. long: the reply may run past one call's output, which
// the next call continues, each with the deadline's time. The meta is what
// it used, on failure too.
func plainCall(ctx context.Context, run Run, msgs []Message, long bool) (string, Meta, error) {
	if run.Now == nil {
		run.Now = time.Now
	}
	if run.Deadline <= 0 {
		run.Deadline = DefaultDeadline
	}
	if long {
		run.Deadline *= 1 + MaxContinues
	}
	run.Tools, run.Web = nil, nil
	run.Turn.ProviderWeb, run.Turn.Web = false, nil
	discard := Sink{Delta: func(Delta) error { return nil }, Activity: func(Activity) error { return nil }}
	r := newAnalysisRun(run, discard)
	r.plain, r.long = true, long
	c, err := r.loop(ctx, msgs)
	if err != nil {
		return "", r.meta(), err
	}
	text := strings.TrimSpace(c.raw)
	if text == "" {
		return "", r.meta(), &RunError{Code: CodeMalformedOutput, Cause: errors.New("the reply is empty")}
	}
	return text, r.meta(), nil
}

// TranslateSelection translates a selection in the light of its sentence.
func TranslateSelection(ctx context.Context, run Run, in SelectionInput) (string, Meta, error) {
	return plainCall(ctx, run, in.Messages(SelectionTranslationPrompt), false)
}

// ExplainSelection explains a word or phrase (kind) in the light of its
// sentence, as a structured result; a reply that is not one is
// malformed output.
func ExplainSelection(ctx context.Context, run Run, in SelectionInput, kind string) (lookup.Result, Meta, error) {
	text, meta, err := plainCall(ctx, run, in.Messages(SelectionExplanationPrompt), false)
	if err != nil {
		return lookup.Result{}, meta, err
	}
	r, err := lookup.ParseExplanation(text, kind, dict.Shown(in.Text))
	if err != nil {
		return lookup.Result{}, meta, &RunError{Code: CodeMalformedOutput, Cause: err}
	}
	return r, meta, nil
}
