package assistant_test

import (
	"strings"

	"github.com/Bank5y/keine/internal/assistant"
	"testing"
)

func TestAReportOnAPaperIsWrittenAsOneOnAPaper(t *testing.T) {
	sys := assistant.ReportContext{Paper: true}.Messages()[0].Content
	if !strings.Contains(sys, "读者在读一篇论文时") || strings.Contains(sys, "读一门课程") {
		t.Errorf("a paper's report prompt: %.80q", sys)
	}
	if assistant.ReportPromptOf(true).Version == assistant.ReportPrompt.Version {
		t.Error("a paper's report prompt shares the course's id")
	}
	if sys := (assistant.ReportContext{}).Messages()[0].Content; !strings.Contains(sys, "读者在读一门课程时") {
		t.Errorf("a course's report prompt: %.80q", sys)
	}
}
