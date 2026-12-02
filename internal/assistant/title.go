package assistant

import (
	"context"
	_ "embed"
	"errors"
	"strings"
)

// A paper's translated title (#288): its title in Simplified Chinese, one
// call, no tools, no web.

//go:embed prompts/paper_title.md
var paperTitleSystem string

var TitlePrompt = Prompt{Version: "paper-title-1", System: strings.TrimSpace(paperTitleSystem)}

// TitleInput is a paper's title, with its abstract to read it by.
type TitleInput struct {
	Title    string
	Abstract string
}

func (in TitleInput) Messages() []Message {
	return []Message{{Role: RoleSystem, Content: TitlePrompt.System},
		{Role: RoleUser, Content: "## 标题\n" + in.Title + "\n\n## 摘要\n" + in.Abstract}}
}

// TranslateTitle translates a paper's title. A reply that is not one line
// is a *RunError of CodeMalformedOutput. The meta is what it used, on
// failure too.
func TranslateTitle(ctx context.Context, run Run, in TitleInput) (string, Meta, error) {
	reply, meta, err := plainCall(ctx, run, in.Messages(), false)
	if err != nil {
		return "", meta, err
	}
	reply = strings.Trim(strings.TrimSpace(reply), "\"“”《》「」")
	if reply == "" || strings.Contains(reply, "\n") || len([]rune(reply)) > 300 {
		return "", meta, &RunError{Code: CodeMalformedOutput, Cause: errors.New("the title is not one line")}
	}
	return reply, meta, nil
}
