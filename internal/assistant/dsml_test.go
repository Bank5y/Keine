package assistant

import (
	"context"
	"strings"
	"testing"
)

func TestStripDSMLRemovesLeakedBlocksAndPreservesCodeFences(t *testing.T) {
	leaked := "\n\n<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"read_file\">\n<｜｜DSML｜｜ parameter name=\"path\" string=\"true\">konbini.html</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"
	cleaned, found := StripDSML(leaked)
	if !found || cleaned != "" {
		t.Fatalf("StripDSML(leaked) = (%q, %v), want (\"\", true)", cleaned, found)
	}

	mixed := "这是正常回答。\n\n<｜DSML｜invoke name=\"web_search\"><｜DSML｜parameter name=\"query\">test</｜DSML｜parameter></｜DSML｜invoke>"
	cleaned, found = StripDSML(mixed)
	if !found || cleaned != "这是正常回答。" {
		t.Fatalf("StripDSML(mixed) = (%q, %v)", cleaned, found)
	}

	// Code fence explaining DSML must stay untouched.
	doc := "DeepSeek DSML 示例：\n```xml\n<｜DSML｜ calls>\n<｜DSML｜ invoke name=\"read_file\"></｜DSML｜ invoke>\n</｜DSML｜ calls>\n```\n"
	cleaned, found = StripDSML(doc)
	if found || cleaned != doc {
		t.Fatalf("StripDSML altered fenced code block: found=%v cleaned=%q", found, cleaned)
	}
}

func TestDSMLStreamFilterByteByByteAndNormalHTML(t *testing.T) {
	input := "前文说明。\n\n<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"read_file\">\n<｜｜DSML｜｜ parameter name=\"path\" string=\"true\">konbini.html</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>\n后文继续 <div>ok</div> 且 a < b。"
	f := newDSMLStreamFilter()
	var out strings.Builder
	// Feed 1 byte at a time to exercise UTF-8 pipe boundaries and partial openers.
	for i := 0; i < len(input); i++ {
		out.WriteString(f.Feed(input[i : i+1]))
	}
	out.WriteString(f.Flush())
	if !f.SawDSML() {
		t.Fatal("expected SawDSML() == true")
	}
	got := out.String()
	if strings.Contains(got, "DSML") || strings.Contains(got, "read_file") {
		t.Fatalf("DSML leaked through stream filter: %q", got)
	}
	if !strings.Contains(got, "前文说明。") || !strings.Contains(got, "后文继续 <div>ok</div> 且 a < b。") {
		t.Fatalf("normal prose/HTML lost: %q", got)
	}
}

func TestFollowupRemediesLeakedDSMLAndDisallowedToolCallWhenAnswering(t *testing.T) {
	// Case 1: Model leaks raw DSML on plain followup -> filtered from stream, remedied cleanly without poisoning msgs.
	var seenMsgs [][]Message
	step := 0
	adapter := adapterFunc(func(_ context.Context, req Request, emit func(Event) error) (Result, error) {
		seenMsgs = append(seenMsgs, req.Messages)
		step++
		if step == 1 {
			_ = emit(Event{Kind: EventText, Text: "\n\n<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"read_file\">\n"})
			_ = emit(Event{Kind: EventText, Text: "<｜｜DSML｜｜ parameter name=\"path\" string=\"true\">a.html</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"})
			return Result{Finish: FinishStop}, nil
		}
		_ = emit(Event{Kind: EventText, Text: "这是正常整理后的文字回答。"})
		return Result{Finish: FinishStop}, nil
	})

	var streamed strings.Builder
	out, meta, err := Followup(context.Background(), Run{
		Turn: Turn{Model: "deepseek-flash", Adapter: adapter},
	}, []Message{{Role: RoleUser, Content: "继续"}}, Sink{
		Delta: func(d Delta) error {
			if d.Reset {
				streamed.Reset()
			} else {
				streamed.WriteString(d.Text)
			}
			return nil
		},
		Activity: func(Activity) error { return nil },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "这是正常整理后的文字回答。" || streamed.String() != "这是正常整理后的文字回答。" {
		t.Fatalf("out=%q streamed=%q", out.Text, streamed.String())
	}
	if meta.Remedies != 1 {
		t.Fatalf("remedies = %d, want 1", meta.Remedies)
	}
	// Verify raw DSML was NOT appended into retry messages!
	for _, m := range seenMsgs[1] {
		if strings.Contains(m.Content, "DSML") {
			t.Fatalf("poisoned DSML leaked into remedy request: %+v", m)
		}
	}

	// Case 2: Model returns a structured tool call on the answering turn (e.g. DeepSeek keepAutoOnNone) -> rejected with synthetic tool result and remedied cleanly.
	ws := NewWorkspace(nil)
	callNum := 0
	adapter2 := adapterFunc(func(_ context.Context, req Request, emit func(Event) error) (Result, error) {
		callNum++
		if callNum <= FollowupMaxSteps {
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "t", Name: ToolReadFile, Arguments: `{"path":"missing.txt"}`}})
			return Result{Finish: FinishToolCalls}, nil
		}
		if callNum == FollowupMaxSteps+1 {
			// Disobedient tool call on the answering turn!
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "late", Name: ToolReadFile, Arguments: `{"path":"missing.txt"}`}})
			return Result{Finish: FinishToolCalls}, nil
		}
		_ = emit(Event{Kind: EventText, Text: "工具步数已用完，直接回答。"})
		return Result{Finish: FinishStop}, nil
	})
	out2, meta2, err := Followup(context.Background(), Run{
		Turn:  Turn{Model: "deepseek-flash", Adapter: adapter2},
		Tools: ws.Tools(),
	}, []Message{{Role: RoleUser, Content: "查一下"}}, Sink{
		Delta:    func(Delta) error { return nil },
		Activity: func(Activity) error { return nil },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out2.Text != "工具步数已用完，直接回答。" || meta2.Remedies != 1 {
		t.Fatalf("out2=%q remedies=%d", out2.Text, meta2.Remedies)
	}
}

func TestFollowupContextSanitizesHistoricalDSML(t *testing.T) {
	fc := FollowupContext{
		Free: true,
		History: []Exchange{{
			Asked: Asked{Text: "把addons内联"},
			Reply: "\n\n<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"read_file\"></｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>",
		}},
	}
	msgs := fc.Messages(Asked{Text: "继续生成"})
	for _, m := range msgs {
		if strings.Contains(m.Content, "DSML") {
			t.Fatalf("historical DSML was not sanitized: %+v", m)
		}
	}
}
