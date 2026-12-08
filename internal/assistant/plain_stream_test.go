package assistant

import (
	"context"
	"strings"
	"testing"
)

func TestFollowupPreservesTextAcrossToolStepsWithoutReset(t *testing.T) {
	ws := NewWorkspace([]WorkspaceFile{{Path: "app.html", Content: "<h1>v1</h1>"}})
	var seenMsgs [][]Message
	callNum := 0
	adapter := adapterFunc(func(_ context.Context, req Request, emit func(Event) error) (Result, error) {
		seenMsgs = append(seenMsgs, req.Messages)
		callNum++
		switch callNum {
		case 1:
			_ = emit(Event{Kind: EventReasoning, Text: "inspect file first"})
			_ = emit(Event{Kind: EventText, Text: "我先检查一下现有页面结构。"})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c1", Name: ToolReadFile, Arguments: `{"path":"app.html"}`}})
			return Result{Finish: FinishToolCalls}, nil
		case 2:
			_ = emit(Event{Kind: EventReasoning, Text: "apply edit"})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c2", Name: ToolWriteFile, Arguments: `{"path":"app.html","content":"<h1>v2</h1>"}`}})
			return Result{Finish: FinishToolCalls}, nil
		default:
			_ = emit(Event{Kind: EventReasoning, Text: "summarize"})
			_ = emit(Event{Kind: EventText, Text: "\n已更新 `app.html`，"})
			_ = emit(Event{Kind: EventText, Text: "标题改为 v2。"})
			return Result{Finish: FinishStop}, nil
		}
	})

	var streamed strings.Builder
	resets := 0
	out, meta, err := Followup(context.Background(), Run{
		Turn:  Turn{Model: "deepseek-flash", Adapter: adapter, Thinking: true},
		Tools: ws.Tools(),
	}, []Message{{Role: RoleUser, Content: "把标题改成 v2"}}, Sink{
		Delta: func(d Delta) error {
			if d.Reset {
				resets++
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
	const want = "我先检查一下现有页面结构。\n\n已更新 `app.html`，标题改为 v2。"
	if resets != 0 {
		t.Fatalf("expected 0 resets in plain followup, got %d", resets)
	}
	if streamed.String() != want {
		t.Fatalf("streamed = %q, want %q", streamed.String(), want)
	}
	if out.Text != want {
		t.Fatalf("out.Text = %q, want %q", out.Text, want)
	}
	if meta.Steps != 2 {
		t.Fatalf("meta.Steps = %d, want 2", meta.Steps)
	}
	// Step 2 received Step 1's exact assistant content alongside tool calls.
	if len(seenMsgs) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(seenMsgs))
	}
	var step1Assistant string
	for _, m := range seenMsgs[1] {
		if m.Role == RoleAssistant {
			step1Assistant = m.Content
		}
	}
	if step1Assistant != "我先检查一下现有页面结构。" {
		t.Fatalf("step 1 assistant msg = %q", step1Assistant)
	}
}

func TestFollowupMultiStepTextPreservedAcrossContinuationAndDSMLRemedy(t *testing.T) {
	ws := NewWorkspace([]WorkspaceFile{{Path: "note.md", Content: "old"}})
	// Case 1: Step 1 writes prose + tool call; Step 2 hits FinishLength and continues cleanly without duplicating Step 1.
	var prefixSeen string
	callNum := 0
	adapter := adapterFunc(func(_ context.Context, req Request, emit func(Event) error) (Result, error) {
		callNum++
		switch callNum {
		case 1:
			_ = emit(Event{Kind: EventText, Text: "先看下笔记。"})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c1", Name: ToolReadFile, Arguments: `{"path":"note.md"}`}})
			return Result{Finish: FinishToolCalls}, nil
		case 2:
			_ = emit(Event{Kind: EventText, Text: "第一半结论，"})
			return Result{Finish: FinishLength}, nil
		default:
			if last := req.Messages[len(req.Messages)-1]; last.Prefix {
				prefixSeen = last.Content
			}
			_ = emit(Event{Kind: EventText, Text: "第二半结论。"})
			return Result{Finish: FinishStop}, nil
		}
	})

	var streamed strings.Builder
	resets := 0
	out, _, err := Followup(context.Background(), Run{
		Turn:  Turn{Model: "deepseek-flash", Adapter: adapter},
		Tools: ws.Tools(),
	}, []Message{{Role: RoleUser, Content: "分析一下"}}, Sink{
		Delta: func(d Delta) error {
			if d.Reset {
				resets++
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
	const want = "先看下笔记。\n\n第一半结论，第二半结论。"
	if resets != 0 || out.Text != want || streamed.String() != want {
		t.Fatalf("resets=%d out=%q streamed=%q want=%q", resets, out.Text, streamed.String(), want)
	}
	if prefixSeen != "第一半结论，" {
		t.Fatalf("prefix continuation carried %q, want only step 2 text", prefixSeen)
	}

	// Case 2: Step 1 writes prose + tool call; Step 2 leaks pure DSML -> remedies cleanly without wiping Step 1.
	callNum2 := 0
	adapter2 := adapterFunc(func(_ context.Context, _ Request, emit func(Event) error) (Result, error) {
		callNum2++
		switch callNum2 {
		case 1:
			_ = emit(Event{Kind: EventText, Text: "先检查文件。"})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c1", Name: ToolReadFile, Arguments: `{"path":"note.md"}`}})
			return Result{Finish: FinishToolCalls}, nil
		case 2:
			_ = emit(Event{Kind: EventText, Text: "\n\n<｜｜DSML｜｜ calls><｜｜DSML｜｜ invoke name=\"read_file\"></｜｜DSML｜｜ invoke></｜｜DSML｜｜ calls>"})
			return Result{Finish: FinishStop}, nil
		default:
			_ = emit(Event{Kind: EventText, Text: "检查完毕，内容正常。"})
			return Result{Finish: FinishStop}, nil
		}
	})
	var streamed2 strings.Builder
	resets2 := 0
	out2, meta2, err := Followup(context.Background(), Run{
		Turn:  Turn{Model: "deepseek-flash", Adapter: adapter2},
		Tools: ws.Tools(),
	}, []Message{{Role: RoleUser, Content: "检查一下"}}, Sink{
		Delta: func(d Delta) error {
			if d.Reset {
				resets2++
				streamed2.Reset()
			} else {
				streamed2.WriteString(d.Text)
			}
			return nil
		},
		Activity: func(Activity) error { return nil },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const want2 = "先检查文件。\n\n检查完毕，内容正常。"
	if resets2 != 0 || meta2.Remedies != 1 || out2.Text != want2 || streamed2.String() != want2 {
		t.Fatalf("resets=%d remedies=%d out=%q streamed=%q", resets2, meta2.Remedies, out2.Text, streamed2.String())
	}
}

func TestFollowupClearsWhitespaceOnlyBeforeToolCallAndInquirePreservesProse(t *testing.T) {
	ws := NewWorkspace([]WorkspaceFile{{Path: "a.txt", Content: "ok"}})
	callNum := 0
	adapter := adapterFunc(func(_ context.Context, _ Request, emit func(Event) error) (Result, error) {
		callNum++
		if callNum == 1 {
			_ = emit(Event{Kind: EventText, Text: "\n\n"})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c1", Name: ToolReadFile, Arguments: `{"path":"a.txt"}`}})
			return Result{Finish: FinishToolCalls}, nil
		}
		_ = emit(Event{Kind: EventText, Text: "干净的最终回答。"})
		return Result{Finish: FinishStop}, nil
	})
	var streamed strings.Builder
	out, _, err := Followup(context.Background(), Run{
		Turn:  Turn{Model: "deepseek-flash", Adapter: adapter},
		Tools: ws.Tools(),
	}, []Message{{Role: RoleUser, Content: "看下 a.txt"}}, Sink{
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
	if out.Text != "干净的最终回答。" || streamed.String() != "干净的最终回答。" {
		t.Fatalf("out=%q streamed=%q", out.Text, streamed.String())
	}

	// Inquire also preserves multi-step prose without reset.
	inqCall := 0
	inqAdapter := adapterFunc(func(_ context.Context, _ Request, emit func(Event) error) (Result, error) {
		inqCall++
		if inqCall == 1 {
			_ = emit(Event{Kind: EventText, Text: "先读一下背景。"})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c1", Name: ToolReadFile, Arguments: `{"path":"a.txt"}`}})
			return Result{Finish: FinishToolCalls}, nil
		}
		_ = emit(Event{Kind: EventText, Text: "结论是 ok。"})
		return Result{Finish: FinishStop}, nil
	})
	var inqStreamed strings.Builder
	inqResets := 0
	got, _, err := Inquire(context.Background(), Run{
		Turn:  Turn{Model: "deepseek-flash", Adapter: inqAdapter},
		Tools: ws.Tools(),
	}, []Message{{Role: RoleUser, Content: "问一下"}}, Sink{
		Delta: func(d Delta) error {
			if d.Reset {
				inqResets++
				inqStreamed.Reset()
			} else {
				inqStreamed.WriteString(d.Text)
			}
			return nil
		},
		Activity: func(Activity) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	const wantInq = "先读一下背景。\n\n结论是 ok。"
	if inqResets != 0 || got != wantInq || inqStreamed.String() != wantInq {
		t.Fatalf("inqResets=%d got=%q streamed=%q", inqResets, got, inqStreamed.String())
	}
}
