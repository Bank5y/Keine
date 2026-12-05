package assistant_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
)

func TestInquiryPromptsIncludeQuestionAndFollowupBackgroundDropsIt(t *testing.T) {
	p := assistant.Passage{
		CourseTitle: "分布式系统",
		LessonKey:   "01",
		Path:        []string{"第一章", "共识"},
		Quote:       "任期",
		Lesson:      "这一讲讨论<selected>任期</selected>。",
		Question:    "为什么任期必须单调递增？",
	}
	msgs := assistant.InquiryPromptOf(assistant.Turn{}).Messages(p)
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2", len(msgs))
	}
	if !strings.Contains(msgs[1].Content, "## 读者的问题\n为什么任期必须单调递增？") {
		t.Errorf("user message missing question section: %q", msgs[1].Content)
	}
	if !strings.Contains(msgs[0].Content, "问询") {
		t.Errorf("system prompt missing 问询: %.80q", msgs[0].Content)
	}
	if assistant.InquiryPromptOf(assistant.Turn{Web: &assistant.WebRoute{}}).System == assistant.InquiryPrompt.System {
		t.Error("web inquiry prompt matches non-web prompt")
	}

	pp := assistant.PaperPassage{
		Title:     "Attention Is All You Need",
		SectionID: "S3",
		Path:      []string{"3 Model Architecture"},
		Quote:     "scaled dot-product attention",
		Section:   "We call our particular attention <selected>scaled dot-product attention</selected>.",
		Question:  "为什么要除以 sqrt(d_k)？",
	}
	pmsgs := assistant.PaperInquiryPromptOf(assistant.Turn{}).PaperMessages(pp)
	if !strings.Contains(pmsgs[1].Content, "## 读者的问题\n为什么要除以 sqrt(d_k)？") {
		t.Errorf("paper user message missing question section: %q", pmsgs[1].Content)
	}
	if assistant.PaperInquiryPromptOf(assistant.Turn{Web: &assistant.WebRoute{}}).System == assistant.PaperInquiryPrompt.System {
		t.Error("paper web inquiry prompt matches non-web prompt")
	}

	// Follow-up background keeps course/paper info and selection, not the lesson or the inquiry question.
	fmsgs := assistant.FollowupContext{
		Snapshot:      msgs,
		FirstQuestion: "为什么任期必须单调递增？",
		FirstReply:    "# 任期递增\n\n为了区分新旧领导者。",
	}.Messages(assistant.Asked{Text: "展开说说"})
	bg := fmsgs[1].Content
	if !strings.Contains(bg, "## 课程信息") || !strings.Contains(bg, "## 选中的原文") {
		t.Errorf("background missing course info or selection: %q", bg)
	}
	if strings.Contains(bg, "## 读者的问题") || strings.Contains(bg, "## 本讲全文") {
		t.Errorf("background leaked question or lesson: %q", bg)
	}
}

func TestInquireStreamsFreeFormMarkdownWithoutTags(t *testing.T) {
	reply := "## 直接回答\n\n这里不需要固定标签，直接解释即可。\n\n- 要点一\n- 要点二"
	s := &script{calls: []call{{reply, assistant.FinishStop, 40}}}
	var streamed strings.Builder
	got, _, err := assistant.Inquire(context.Background(), assistant.Run{Turn: turn(s)}, []assistant.Message{
		{Role: assistant.RoleSystem, Content: assistant.InquiryPrompt.System},
		{Role: assistant.RoleUser, Content: "问题"},
	}, assistant.Sink{
		Delta: func(d assistant.Delta) error {
			streamed.WriteString(d.Text)
			return nil
		},
		Activity: func(assistant.Activity) error { return nil },
	})
	if err != nil {
		t.Fatalf("Inquire failed: %v", err)
	}
	if got != reply {
		t.Errorf("got %q, want %q", got, reply)
	}
	if streamed.String() != reply {
		t.Errorf("streamed %q, want %q", streamed.String(), reply)
	}
}
