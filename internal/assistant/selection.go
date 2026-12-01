package assistant

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Selection translation (#258): what a dictionary cannot answer. A
// sentence (or a word's sentence) translated, and a term the dictionary
// lacks told as a proper noun or not; one call each, no tools, no web.

//go:embed prompts/selection_translation.md
var selectionTranslationSystem string

//go:embed prompts/selection_entity.md
var selectionEntitySystem string

var (
	SelectionTranslationPrompt = Prompt{Version: "selection-translation-1", System: strings.TrimSpace(selectionTranslationSystem)}
	SelectionEntityPrompt      = Prompt{Version: "selection-entity-1", System: strings.TrimSpace(selectionEntitySystem)}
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

// Entity is a term told as a proper noun: its usual Chinese name ("通常不
// 译" when it is not translated), what kind of thing it is and a line on
// it. Entity false: not a proper noun.
type Entity struct {
	Entity   bool   `json:"entity"`
	Name     string `json:"name,omitempty"`
	Category string `json:"category,omitempty"`
	Intro    string `json:"intro,omitempty"`
}

// TellEntity asks whether a term the dictionary lacks is a proper noun.
func TellEntity(ctx context.Context, run Run, in SelectionInput) (Entity, Meta, error) {
	text, meta, err := plainCall(ctx, run, in.Messages(SelectionEntityPrompt), false)
	if err != nil {
		return Entity{}, meta, err
	}
	var e Entity
	from, to := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if from < 0 || to < from || json.Unmarshal([]byte(text[from:to+1]), &e) != nil {
		return Entity{}, meta, &RunError{Code: CodeMalformedOutput, Cause: errors.New("no entity object in the reply")}
	}
	return e, meta, nil
}
