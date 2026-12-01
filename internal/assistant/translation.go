package assistant

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"
)

//go:embed prompts/paper_translation.md
var paperTranslationSystem string

// TranslationPrompt is the prompt of a paper's full translation (#255): a
// batch of sentences in, their translations out, one to one.
var TranslationPrompt = Prompt{Version: "paper-translation-1", System: strings.TrimSpace(paperTranslationSystem)}

// TranslationInput is one request of a full translation: the paper, the
// section of the batch and its sentences as a JSON array of {id, text}.
type TranslationInput struct {
	PaperTitle string
	Section    string
	Sentences  string
}

// Messages is the request of a batch.
func (in TranslationInput) Messages() []Message {
	var b strings.Builder
	b.WriteString(headPaperInfo + "\n论文：" + in.PaperTitle)
	if in.Section != "" {
		b.WriteString("\n\n## 所在的节\n" + in.Section)
	}
	b.WriteString("\n\n## 要翻译的句子\n" + in.Sentences)
	return []Message{{Role: RoleSystem, Content: TranslationPrompt.System}, {Role: RoleUser, Content: b.String()}}
}

// Translate sends one batch of a full translation on the turn's model,
// with no tools and no web, and returns its reply as written; reading and
// checking it is the caller's. An empty reply is a *RunError of
// CodeMalformedOutput. The meta is what it used, on failure too.
func Translate(ctx context.Context, run Run, in TranslationInput) (string, Meta, error) {
	if run.Now == nil {
		run.Now = time.Now
	}
	if run.Deadline <= 0 {
		run.Deadline = DefaultDeadline
	}
	run.Deadline *= 1 + MaxContinues
	run.Tools, run.Web = nil, nil
	run.Turn.ProviderWeb, run.Turn.Web = false, nil
	discard := Sink{Delta: func(Delta) error { return nil }, Activity: func(Activity) error { return nil }}
	r := newAnalysisRun(run, discard)
	r.plain, r.long = true, true
	c, err := r.loop(ctx, in.Messages())
	if err != nil {
		return "", r.meta(), err
	}
	if strings.TrimSpace(c.raw) == "" {
		return "", r.meta(), &RunError{Code: CodeMalformedOutput, Cause: errors.New("the translation is empty")}
	}
	return c.raw, r.meta(), nil
}
