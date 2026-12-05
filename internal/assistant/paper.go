package assistant

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"
)

// A paper is read as a course is (#241): an analysis of a selection with
// its context, then a dialogue; what a run is not given, it looks up with
// the paper tools, which reach only the paper it is on.

// The sources of a paper's analysis.
const (
	SourcePaperInfo    Source = "paper_info"
	SourcePaperOutline Source = "paper_outline"
	// SourcePaperSection is the section of the selection, the selected
	// place marked, with the references the selection cites.
	SourcePaperSection Source = "paper_section"
)

const (
	headPaperInfo    = "## 论文信息"
	headPaperOutline = "## 节目录"
	headPaperSection = "## 选中处所在的节"
)

var (
	//go:embed prompts/paper_analysis.md
	paperAnalysisSystem string
	//go:embed prompts/paper_inquiry.md
	paperInquirySystem string
	//go:embed prompts/paper_followup.md
	paperFollowupSystem string
)

// PaperAnalysisPrompt and PaperAnalysisWebPrompt are the analysis prompts
// of a paper, without and with the paragraph on searching the web.
var (
	PaperAnalysisPrompt    = paperAnalysisPrompt("")
	PaperAnalysisWebPrompt = paperAnalysisPrompt(analysisWeb)
	PaperInquiryPrompt     = paperInquiryPrompt("")
	PaperInquiryWebPrompt  = paperInquiryPrompt(inquiryWeb)
	// PaperFollowupPrompt is the prompt of a turn after a paper's analysis.
	PaperFollowupPrompt = newPrompt("paper-followup-1", paperFollowupSystem, DefaultStyle)
)

func paperAnalysisPrompt(web string) Prompt {
	if web != "" {
		web = "\n" + strings.TrimSpace(strings.NewReplacer("课程之外", "论文之外", "答案在课程里", "答案在论文里").Replace(web)) + "\n"
	}
	system := strings.Replace(paperAnalysisSystem, "{{WEB}}", web, 1)
	return newPrompt("paper-analysis-1", system, DefaultStyle, SourcePaperInfo, SourcePaperOutline, SourceSelection, SourcePaperSection)
}

func paperInquiryPrompt(web string) Prompt {
	if web != "" {
		web = "\n" + strings.TrimSpace(strings.ReplaceAll(web, "课程之外", "论文之外")) + "\n"
	}
	system := strings.Replace(paperInquirySystem, "{{WEB}}", web, 1)
	return newPrompt("paper-inquiry-1", system, DefaultStyle, SourcePaperInfo, SourcePaperOutline, SourceSelection, SourcePaperSection, SourceQuestion)
}

// PaperAnalysisPromptOf is the paper analysis prompt of a run on t.
func PaperAnalysisPromptOf(t Turn) Prompt {
	if t.Searches() {
		return PaperAnalysisWebPrompt
	}
	return PaperAnalysisPrompt
}

// PaperInquiryPromptOf is the paper inquiry prompt of a run on t.
func PaperInquiryPromptOf(t Turn) Prompt {
	if t.Searches() {
		return PaperInquiryWebPrompt
	}
	return PaperInquiryPrompt
}

// PaperPassage is a selection in a paper and what surrounds it.
type PaperPassage struct {
	Title      string
	Authors    string
	Categories string
	Abstract   string
	// Outline lists the sections, each "[id] number title", subsections
	// indented two spaces.
	Outline []string
	// Path is where the selection sits: its section, then subsection.
	Path []string
	// SectionID identifies the section of the selection, which the tools
	// take; "" when no section holds it, and Path and Section are empty.
	SectionID string
	Quote     string
	// Translated is what the reader selected in the translation, when
	// they selected there and Quote is the original it maps to (#257).
	Translated string
	// Section is the section's text with the selected place wrapped in
	// SelectedOpen and SelectedClose (left unmarked when it cannot be
	// told apart); formulas are their TeX between dollars.
	Section string
	// Cited are the references the selection cites.
	Cited []string
	// Question is the reader's custom question for an inquiry turn.
	Question string
}

// PaperMessages puts the prompt and a paper passage's sources together as
// a request's messages.
func (p Prompt) PaperMessages(in PaperPassage) []Message {
	var parts []string
	for _, s := range p.Sources {
		parts = append(parts, in.section(s))
	}
	return []Message{
		{Role: RoleSystem, Content: p.System},
		{Role: RoleUser, Content: strings.Join(parts, "\n\n")},
	}
}

func (in PaperPassage) section(s Source) string {
	var b strings.Builder
	switch s {
	case SourcePaperInfo:
		b.WriteString(headPaperInfo + "\n论文：" + in.Title)
		if in.Authors != "" {
			b.WriteString("\n作者：" + in.Authors)
		}
		if in.Categories != "" {
			b.WriteString("\n分类：" + in.Categories)
		}
		if in.Abstract != "" {
			b.WriteString("\n摘要：" + in.Abstract)
		}
	case SourcePaperOutline:
		b.WriteString(headPaperOutline + "（方括号里是节的标识）")
		for _, l := range in.Outline {
			b.WriteString("\n" + l)
		}
	case SourceSelection:
		if in.SectionID == "" {
			fmt.Fprintf(&b, "%s\n位置：没能在正文的节里定位到这段选文\n「%s」", headSelection, in.Quote)
		} else {
			fmt.Fprintf(&b, "%s\n位置：%s（[%s]）\n「%s」", headSelection, strings.Join(in.Path, " › "), in.SectionID, in.Quote)
		}
		if in.Translated != "" {
			fmt.Fprintf(&b, "\n读者是在译文中选中的：「%s」。要分析的是这几个词：上面是它们所在的整句原文，只作上下文。先找出原文里和这几个词对应的部分，围绕那一部分作答，不要去解析整句；措辞以原文为准，必要时说明译文和原文的出入。", in.Translated)
		}
	case SourcePaperSection:
		if in.SectionID == "" {
			fmt.Fprintf(&b, "%s\n没能在正文的节里定位到这段选文，所以这里没有给出所在节的全文。需要上下文时，用 search_paper 查选文里的词，或用 read_section 读相关的节。", headPaperSection)
		} else {
			fmt.Fprintf(&b, "%s（选中处用 %s 标出）\n%s", headPaperSection, SelectedOpen, strings.TrimSpace(in.Section))
		}
		if len(in.Cited) > 0 {
			b.WriteString("\n\n选中处引用的参考文献：")
			for _, c := range in.Cited {
				b.WriteString("\n- " + c)
			}
		}
	case SourceQuestion:
		b.WriteString(headQuestion + "\n" + strings.TrimSpace(in.Question))
	}
	return b.String()
}

// Shelf is a paper as the paper tools read it: the text the reader reads.
type Shelf interface {
	// Sections are the paper's sections and subsections in reading order.
	Sections() []PaperSection
	// Reference is a reference by its number in the bibliography (1 is
	// the first), with the abstract of its arXiv paper when it names one
	// that can be had.
	Reference(ctx context.Context, n int) (string, error)
	// References is how many references the paper has.
	References() int
}

// PaperSection is a section or subsection of a paper: ID is what the
// tools take, Text its text (a section's holds its subsections').
type PaperSection struct {
	ID    string
	Title string
	Sub   bool
	Text  string
}

// Paper tool names, which are also their activities' kinds.
const (
	ToolReadSection   = "read_section"
	ToolSearchPaper   = "search_paper"
	ToolReadReference = "read_reference"
)

type readSectionArgs struct {
	Section string `json:"section" desc:"节或子节的标识，即节目录里方括号中的标识"`
}

type searchPaperArgs struct {
	Query string `json:"query" desc:"要在这篇论文全文里查找的关键词，不区分大小写"`
}

type readReferenceArgs struct {
	Number int `json:"number" desc:"参考文献在文献表里的序号，从 1 开始"`
}

// PaperTools are the read-only tools over the paper a run is on:
// read_section, search_paper and read_reference.
func PaperTools(shelf Shelf) []Tool {
	p := &paperTools{shelf: shelf}
	return []Tool{
		NewTool(ToolReadSection, "读这篇论文的某一节或子节的全文。",
			func(a readSectionArgs) string { return p.title(a.Section) }, p.readSection),
		NewTool(ToolSearchPaper, "在这篇论文的全文里查找关键词，返回出现的节和附近的文字。",
			func(a searchPaperArgs) string { return strings.TrimSpace(a.Query) }, p.searchPaper),
		NewTool(ToolReadReference, "读这篇论文文献表里的一条参考文献；它有 arXiv 编号时附上那篇论文的摘要。",
			func(a readReferenceArgs) string { return fmt.Sprintf("参考文献 %d", a.Number) }, p.readReference),
	}
}

type paperTools struct {
	shelf Shelf
	mu    sync.Mutex
}

func (p *paperTools) find(id string) (PaperSection, bool) {
	for _, s := range p.shelf.Sections() {
		if s.ID == id {
			return s, true
		}
	}
	return PaperSection{}, false
}

func (p *paperTools) title(id string) string {
	if s, ok := p.find(id); ok {
		return s.Title
	}
	return id
}

func (p *paperTools) readSection(_ context.Context, a readSectionArgs) (string, error) {
	s, ok := p.find(strings.TrimSpace(a.Section))
	if !ok {
		return "", Invalid(ErrNotFound, fmt.Sprintf("这篇论文没有标识为 %q 的节。节的标识见上下文里节目录中的方括号。", a.Section))
	}
	text := s.Text
	if utf8.RuneCountInString(text) > MaxLessonRead {
		text = string([]rune(text)[:MaxLessonRead]) + "\n\n（这一节太长，后面的内容没有给出；可以按子节读。）"
	}
	return "# " + s.Title + "\n\n" + text, nil
}

func (p *paperTools) searchPaper(_ context.Context, a searchPaperArgs) (string, error) {
	q := strings.ToLower(strings.TrimSpace(a.Query))
	if q == "" {
		return "", Invalid(ErrInvalidRequest, "关键词不能为空。")
	}
	var b strings.Builder
	hits := 0
	for _, s := range p.shelf.Sections() {
		if s.Sub {
			continue // a section's text holds its subsections'
		}
		lower := strings.ToLower(s.Text)
		for from := 0; hits < maxHits; {
			i := strings.Index(lower[from:], q)
			if i < 0 {
				break
			}
			at := from + i
			start, end := max(0, at-hitContext*3), min(len(s.Text), at+len(q)+hitContext*3)
			for start > 0 && !utf8.RuneStart(s.Text[start]) {
				start--
			}
			for end < len(s.Text) && !utf8.RuneStart(s.Text[end]) {
				end++
			}
			fmt.Fprintf(&b, "- [%s] %s：…%s…\n", s.ID, s.Title, strings.Join(strings.Fields(s.Text[start:end]), " "))
			hits++
			from = at + len(q)
		}
	}
	if hits == 0 {
		return fmt.Sprintf("全文里没有找到「%s」。", a.Query), nil
	}
	return strings.TrimSpace(b.String()), nil
}

func (p *paperTools) readReference(ctx context.Context, a readReferenceArgs) (string, error) {
	if a.Number < 1 || a.Number > p.shelf.References() {
		return "", Invalid(ErrNotFound, fmt.Sprintf("文献表里没有第 %d 条（共 %d 条）。", a.Number, p.shelf.References()))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.shelf.Reference(ctx, a.Number)
}
