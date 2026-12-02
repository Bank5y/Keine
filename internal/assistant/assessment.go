package assistant

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// A paper's difficulty assessment (#289): one call, no tools, no web, that
// scores how hard the paper is to read, from its metadata or its text.

//go:embed prompts/paper_assessment.md
var paperAssessmentSystem string

var AssessmentPrompt = Prompt{Version: "paper-assessment-1", System: strings.TrimSpace(paperAssessmentSystem)}

// Dimensions are the dimensions an assessment scores, overall aside, in
// the order the card shows them.
var Dimensions = []string{"math", "prerequisites", "abstraction", "experiments", "length"}

// Score is a 1–5 score and its reason.
type Score struct {
	Score  int    `json:"score"`
	Reason string `json:"reason"`
}

// Scores are an assessment's scores: overall, and one per dimension.
type Scores map[string]Score

// AssessmentInput is what an assessment reads: the paper's metadata, and
// its text when there is one to read (Body: its plain text, cut to fit).
type AssessmentInput struct {
	Title      string
	Categories []string
	Comments   string
	Abstract   string
	Stats      string
	Outline    string
	Body       string
	// Cut: the body was cut short to fit
	Cut bool
}

func (in AssessmentInput) Messages() []Message {
	var b strings.Builder
	b.WriteString("## 标题\n" + in.Title)
	if len(in.Categories) > 0 {
		b.WriteString("\n\n## 分类\n" + strings.Join(in.Categories, ", "))
	}
	if in.Comments != "" {
		b.WriteString("\n\n## 作者附注\n" + in.Comments)
	}
	b.WriteString("\n\n## 摘要\n" + in.Abstract)
	if in.Body != "" {
		if in.Stats != "" {
			b.WriteString("\n\n## 正文统计\n" + in.Stats)
		}
		if in.Outline != "" {
			b.WriteString("\n\n## 节目录\n" + in.Outline)
		}
		b.WriteString("\n\n## 正文")
		if in.Cut {
			b.WriteString("（太长，只给出前面一部分）")
		}
		b.WriteString("\n" + in.Body)
	}
	return []Message{{Role: RoleSystem, Content: AssessmentPrompt.System}, {Role: RoleUser, Content: b.String()}}
}

// Assess assesses a paper. A reply that is not the scores asked for is a
// *RunError of CodeMalformedOutput. The meta is what it used, on failure
// too.
func Assess(ctx context.Context, run Run, in AssessmentInput) (Scores, Meta, error) {
	reply, meta, err := plainCall(ctx, run, in.Messages(), in.Body != "")
	if err != nil {
		return nil, meta, err
	}
	scores, err := ReadScores(reply)
	if err != nil {
		return nil, meta, &RunError{Code: CodeMalformedOutput, Cause: err}
	}
	return scores, meta, nil
}

// ReadScores reads the scores out of an assessment's reply: overall and
// every dimension, each a whole number 1–5 with a reason.
func ReadScores(reply string) (Scores, error) {
	from, to := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if from < 0 || to < from {
		return nil, errors.New("no JSON object in the reply")
	}
	var raw map[string]struct {
		Score  json.Number `json:"score"`
		Reason string      `json:"reason"`
	}
	if err := json.Unmarshal([]byte(reply[from:to+1]), &raw); err != nil {
		return nil, err
	}
	out := Scores{}
	for _, k := range append([]string{"overall"}, Dimensions...) {
		r, ok := raw[k]
		n, err := r.Score.Int64()
		reason := strings.TrimSpace(r.Reason)
		if !ok || err != nil || n < 1 || n > 5 || reason == "" {
			return nil, fmt.Errorf("%s is not a score 1–5 with a reason", k)
		}
		out[k] = Score{Score: int(n), Reason: reason}
	}
	return out, nil
}
