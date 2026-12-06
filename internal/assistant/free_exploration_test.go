package assistant_test

import (
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
)

func TestFreeFollowupContextOmitsCourseAndPaperBackground(t *testing.T) {
	first := assistant.FollowupContext{Free: true}.Messages(assistant.Asked{Text: "为什么 Transformer 用 Pre-LN？"})
	if len(first) != 2 {
		t.Fatalf("first turn message count = %d, want 2 (system + user)", len(first))
	}
	sys := first[0].Content
	for _, banned := range []string{"read_lesson", "search_course", "read_section", "search_paper", "选中的一段原文"} {
		if strings.Contains(sys, banned) {
			t.Errorf("free followup system prompt must not mention %q", banned)
		}
	}
	for _, required := range []string{"web_search", "write_file"} {
		if !strings.Contains(sys, required) {
			t.Errorf("free followup system prompt should mention %q", required)
		}
	}
	if first[1].Role != assistant.RoleUser || !strings.Contains(first[1].Content, "Pre-LN") {
		t.Errorf("unexpected first user message: %+v", first[1])
	}

	second := assistant.FollowupContext{
		Free: true,
		History: []assistant.Exchange{
			{Asked: assistant.Asked{Text: "为什么 Transformer 用 Pre-LN？"}, Reply: "因为残差路径上梯度更稳定。"},
		},
		Files:   []assistant.WorkspaceFileSummary{{Path: "preln.html", Lines: 20, ByteSize: 512}},
		Citable: []assistant.WebSource{{N: 1, Title: "On Layer Normalization", URL: "https://arxiv.org/abs/2002.04745"}},
	}.Messages(assistant.Asked{Text: "和 Post-LN 的区别是什么？"})
	if len(second) != 4 {
		t.Fatalf("second turn message count = %d, want 4", len(second))
	}
	if !strings.Contains(second[3].Content, "preln.html") || !strings.Contains(second[3].Content, "[1] On Layer Normalization") {
		t.Errorf("second turn user message missing workspace manifest or citable sources: %q", second[3].Content)
	}
}

func TestFreeReportContextOmitsSnapshotAndCourseWording(t *testing.T) {
	msgs := assistant.ReportContext{
		Title: "Pre-LN 与梯度流",
		Free:  true,
		Nodes: []assistant.ReportNode{
			{
				Kind:   "main",
				Name:   "Pre-LN 与梯度流",
				Parent: -1,
				Turns: []assistant.Exchange{
					{Asked: assistant.Asked{Text: "为什么用 Pre-LN？"}, Reply: "梯度直接穿过残差连接。"},
				},
			},
		},
	}.Messages()
	if len(msgs) != 2 {
		t.Fatalf("free report message count = %d, want 2 (no snapshot message)", len(msgs))
	}
	if strings.Contains(msgs[0].Content, "读一门课程") || strings.Contains(msgs[0].Content, "读过这门课") {
		t.Errorf("free report prompt still mentions course wording: %q", msgs[0].Content)
	}
	if assistant.ReportPromptFor(false, true).Version == assistant.ReportPrompt.Version {
		t.Error("free report prompt must have its own version id")
	}
	if !strings.Contains(msgs[1].Content, "为什么用 Pre-LN？") || !strings.Contains(msgs[1].Content, "梯度直接穿过残差连接") {
		t.Errorf("free report user body missing main turns: %q", msgs[1].Content)
	}
}
