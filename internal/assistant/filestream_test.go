package assistant

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestJSONObjectStreamByteByByteWithEscapesAndUTF8(t *testing.T) {
	payload := `{"append": true, "meta": {"nested": [1, "{\"ignore\":true}"]}, "path": "viz/chart.html", "content": "第一行\n\"引用\"\\斜杠\t\u4e2d\u6587\uD83D\uDE00\nend"}`

	gotStr := map[string]*strings.Builder{}
	doneStr := map[string]bool{}
	gotPrim := map[string]string{}
	s := newJSONObjectStream(
		func(k, delta string, done bool) {
			b := gotStr[k]
			if b == nil {
				b = &strings.Builder{}
				gotStr[k] = b
			}
			b.WriteString(delta)
			if done {
				doneStr[k] = true
			}
		},
		func(k, raw string) {
			gotPrim[k] = raw
		},
	)

	// Feed literally 1 byte at a time so every multi-byte UTF-8 rune, escape
	// sequence, and UTF-16 surrogate pair is split across chunk boundaries.
	for i := 0; i < len(payload); i++ {
		s.feed(payload[i : i+1])
	}

	if gotPrim["append"] != "true" {
		t.Fatalf("append = %q, want true", gotPrim["append"])
	}
	if !doneStr["path"] || gotStr["path"].String() != "viz/chart.html" {
		t.Fatalf("path = %q (done=%v)", gotStr["path"].String(), doneStr["path"])
	}
	wantContent := "第一行\n\"引用\"\\斜杠\t中文😀\nend"
	if !doneStr["content"] || gotStr["content"].String() != wantContent {
		t.Fatalf("content = %q (done=%v), want %q", gotStr["content"].String(), doneStr["content"], wantContent)
	}
}

func TestFollowupStreamsFileProgressDuringToolCallAndCommit(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		now = now.Add(100 * time.Millisecond)
		return now
	}

	ws := NewWorkspace([]WorkspaceFile{{Path: "app.html", Content: "<h1>Old</h1>\n<p>body</p>"}})
	stepIdx := 0
	adapter := adapterFunc(func(_ context.Context, _ Request, emit func(Event) error) (Result, error) {
		stepIdx++
		switch stepIdx {
		case 1:
			// Simulate thinking -> write_file streamed in chunks -> tool execution
			_ = emit(Event{Kind: EventReasoning, Text: "先想一下结构"})
			_ = emit(Event{Kind: EventToolDelta, ToolDelta: &ToolCallDelta{Key: "call-0", ID: "c1", Name: "write", ArgsDelta: `{"pa`}})
			_ = emit(Event{Kind: EventToolDelta, ToolDelta: &ToolCallDelta{Key: "call-0", ID: "c1", Name: "write_file", ArgsDelta: `th":"new.html","content":"<div>line1\n`}})
			_ = emit(Event{Kind: EventToolDelta, ToolDelta: &ToolCallDelta{Key: "call-0", ID: "c1", Name: "write_file", ArgsDelta: `line2</div>"}`}})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c1", Name: "write_file", Arguments: `{"path":"new.html","content":"<div>line1\nline2</div>"}`}})
			return Result{Finish: FinishToolCalls}, nil
		case 2:
			// Simulate edit_file streamed in chunks
			_ = emit(Event{Kind: EventToolDelta, ToolDelta: &ToolCallDelta{Key: "call-0", ID: "c2", Name: "edit_file", ArgsDelta: `{"path":"app.html","old_text":"<h1>Old</h1>","new_text":"<h1>`}})
			_ = emit(Event{Kind: EventToolDelta, ToolDelta: &ToolCallDelta{Key: "call-0", ID: "c2", Name: "edit_file", ArgsDelta: `New</h1>"}`}})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "c2", Name: "edit_file", Arguments: `{"path":"app.html","old_text":"<h1>Old</h1>","new_text":"<h1>New</h1>"}`}})
			return Result{Finish: FinishToolCalls}, nil
		default:
			_ = emit(Event{Kind: EventText, Text: "已完成创建与修改。"})
			return Result{Finish: FinishStop}, nil
		}
	})

	var acts []Activity
	var files []FileProgress
	out, _, err := Followup(context.Background(), Run{
		Turn:  Turn{Model: "m", Adapter: adapter},
		Tools: ws.Tools(),
		Now:   clock,
	}, []Message{{Role: RoleUser, Content: "写文件并改旧文件"}}, Sink{
		Delta:    func(Delta) error { return nil },
		Activity: func(a Activity) error { acts = append(acts, a); return nil },
		File:     func(f FileProgress) error { files = append(files, f); return nil },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "已完成创建与修改。" {
		t.Fatalf("reply = %q", out.Text)
	}

	// Thinking must end BEFORE write_file starts running.
	thinkDoneIdx, writeRunIdx := -1, -1
	for i, a := range acts {
		if a.Kind == ActivityThinking && a.Status == ActivityDone && thinkDoneIdx < 0 {
			thinkDoneIdx = i
		}
		if a.Kind == ToolWriteFile && a.Status == ActivityRunning && writeRunIdx < 0 {
			writeRunIdx = i
		}
	}
	if thinkDoneIdx < 0 || writeRunIdx < 0 || thinkDoneIdx > writeRunIdx {
		t.Fatalf("expected thinking to end before write_file starts: acts=%+v", acts)
	}

	// Check new.html streamed deltas and final done snapshot share one CallID.
	var newDeltas string
	var newCallID string
	var newDone *FileProgress
	var editPatch string
	var editDone *FileProgress
	for i := range files {
		f := &files[i]
		if f.Tool == ToolWriteFile {
			if newCallID == "" {
				newCallID = f.CallID
			} else if f.CallID != newCallID {
				t.Fatalf("write_file changed CallID from %q to %q", newCallID, f.CallID)
			}
			if f.Status == ActivityRunning {
				newDeltas += f.Delta
			}
			if f.Status == ActivityDone {
				newDone = f
			}
		}
		if f.Tool == ToolEditFile {
			if f.Status == ActivityRunning {
				editPatch += f.Delta
			}
			if f.Status == ActivityDone {
				editDone = f
			}
		}
	}
	if newDeltas != "<div>line1\nline2</div>" {
		t.Fatalf("streamed write_file deltas = %q", newDeltas)
	}
	if newDone == nil || newDone.Path != "new.html" || newDone.Op != "create" || newDone.Content != "<div>line1\nline2</div>" || newDone.Lines != 2 {
		t.Fatalf("unexpected write_file done event: %+v", newDone)
	}
	if editPatch != "<h1>New</h1>" {
		t.Fatalf("streamed edit_file new_text = %q", editPatch)
	}
	if editDone == nil || editDone.Path != "app.html" || editDone.Op != "update" || editDone.Content != "<h1>New</h1>\n<p>body</p>" {
		t.Fatalf("unexpected edit_file done event: %+v", editDone)
	}
}

func TestTruncatedWriteFileEmitsFailedFileProgress(t *testing.T) {
	ws := NewWorkspace(nil)
	stepIdx := 0
	adapter := adapterFunc(func(_ context.Context, _ Request, emit func(Event) error) (Result, error) {
		stepIdx++
		if stepIdx == 1 {
			_ = emit(Event{Kind: EventToolDelta, ToolDelta: &ToolCallDelta{Key: "call-0", ID: "cut1", Name: "write_file", ArgsDelta: `{"path":"big.html","content":"<div>cut`}})
			_ = emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{ID: "cut1", Name: "write_file", Arguments: `{"path":"big.html","content":"<div>cut`}})
			return Result{Finish: FinishLength}, nil
		}
		_ = emit(Event{Kind: EventText, Text: "已取消截断写入。"})
		return Result{Finish: FinishStop}, nil
	})
	var files []FileProgress
	_, _, err := Followup(context.Background(), Run{
		Turn:  Turn{Model: "m", Adapter: adapter},
		Tools: ws.Tools(),
	}, []Message{{Role: RoleUser, Content: "写大文件"}}, Sink{
		Delta:    func(Delta) error { return nil },
		Activity: func(Activity) error { return nil },
		File:     func(f FileProgress) error { files = append(files, f); return nil },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sawRunning, sawFailed bool
	for _, f := range files {
		if f.Path == "big.html" && f.Status == ActivityRunning {
			sawRunning = true
		}
		if f.Path == "big.html" && f.Status == ActivityFailed && f.Error != "" {
			sawFailed = true
		}
	}
	if !sawRunning || !sawFailed {
		t.Fatalf("expected running + failed file events for truncated write_file, got %+v", files)
	}
}

type adapterFunc func(ctx context.Context, req Request, emit func(Event) error) (Result, error)

func (f adapterFunc) Stream(ctx context.Context, req Request, emit func(Event) error) (Result, error) {
	return f(ctx, req, emit)
}
