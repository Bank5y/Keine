package server_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/assistant"
)

const defaultQuotaBytes = 50 * 1024 * 1024

func writeFileStep(id, filePath, content string) step {
	return step{
		events: []assistant.Event{{
			Kind: assistant.EventToolCall,
			ToolCall: &assistant.ToolCall{
				ID:        id,
				Name:      "write_file",
				Arguments: `{"path":"` + filePath + `","content":"` + content + `"}`,
			},
		}},
		result: assistant.Result{Finish: assistant.FinishToolCalls},
	}
}

func editFileStep(id, filePath, oldText, newText string) step {
	return step{
		events: []assistant.Event{{
			Kind: assistant.EventToolCall,
			ToolCall: &assistant.ToolCall{
				ID:        id,
				Name:      "edit_file",
				Arguments: `{"path":"` + filePath + `","old_text":"` + oldText + `","new_text":"` + newText + `"}`,
			},
		}},
		result: assistant.Result{Finish: assistant.FinishToolCalls},
	}
}

func TestAdminUsersListIncludesExplorationStorageAndSortsByUsage(t *testing.T) {
	t.Parallel()
	small := "0123456789"                 // 10 bytes
	large := strings.Repeat("x", 200)     // 200 bytes
	m := newScriptedModel(
		texts(goodAnswer),
		writeFileStep("w1", "a.txt", small),
		texts("alice ok"),
		texts(goodAnswer),
		writeFileStep("w2", "b.txt", large),
		texts("bob ok"),
	)
	a := aiApp(t, m)
	alice := a.user("alice")
	bob := a.user("bob")
	admin := a.admin()

	_, _, expA := pinnedExploration(t, alice)
	_, lastA := ask(t, alice, expA, firstTurn(t, alice, expA), "write small")
	if lastA.name != "done" {
		t.Fatalf("alice ask = %+v", lastA)
	}
	_, _, expB := pinnedExploration(t, bob)
	_, lastB := ask(t, bob, expB, firstTurn(t, bob, expB), "write large")
	if lastB.name != "done" {
		t.Fatalf("bob ask = %+v", lastB)
	}

	users := admin.mustOK(admin.do("GET", "/api/admin/users", nil)).list("users")
	byName := map[string]map[string]any{}
	for _, u := range users {
		um := u.(map[string]any)
		byName[um["username"].(string)] = um
	}
	aliceStorage, ok := byName["alice"]["storage"].(map[string]any)
	if !ok {
		t.Fatalf("missing storage on alice: %v", byName["alice"])
	}
	if int64(aliceStorage["usedBytes"].(float64)) != int64(len(small)) {
		t.Fatalf("alice usedBytes = %v, want %d", aliceStorage["usedBytes"], len(small))
	}
	if int64(aliceStorage["quotaBytes"].(float64)) != defaultQuotaBytes {
		t.Fatalf("alice quotaBytes = %v, want %d", aliceStorage["quotaBytes"], defaultQuotaBytes)
	}
	if aliceStorage["customQuotaBytes"] != nil {
		t.Fatalf("alice customQuotaBytes = %v, want nil", aliceStorage["customQuotaBytes"])
	}
	if int64(aliceStorage["defaultQuotaBytes"].(float64)) != defaultQuotaBytes {
		t.Fatalf("alice defaultQuotaBytes = %v, want %d", aliceStorage["defaultQuotaBytes"], defaultQuotaBytes)
	}
	if int(aliceStorage["fileCount"].(float64)) != 1 {
		t.Fatalf("alice fileCount = %v, want 1", aliceStorage["fileCount"])
	}

	// Descending sort by usage: bob (200) -> alice (10) -> admin (0)
	desc := admin.mustOK(admin.do("GET", "/api/admin/users?sort=storage_desc", nil)).list("users")
	gotDesc := []string{
		desc[0].(map[string]any)["username"].(string),
		desc[1].(map[string]any)["username"].(string),
		desc[2].(map[string]any)["username"].(string),
	}
	if gotDesc[0] != "bob" || gotDesc[1] != "alice" || gotDesc[2] != adminName {
		t.Fatalf("sort=storage_desc order = %v, want [bob alice %s]", gotDesc, adminName)
	}

	// Ascending sort by usage: admin (0) -> alice (10) -> bob (200)
	asc := admin.mustOK(admin.do("GET", "/api/admin/users?sort=storage_asc", nil)).list("users")
	gotAsc := []string{
		asc[0].(map[string]any)["username"].(string),
		asc[1].(map[string]any)["username"].(string),
		asc[2].(map[string]any)["username"].(string),
	}
	if gotAsc[0] != adminName || gotAsc[1] != "alice" || gotAsc[2] != "bob" {
		t.Fatalf("sort=storage_asc order = %v, want [%s alice bob]", gotAsc, adminName)
	}

	// Non-admin still forbidden
	expectError(t, alice.do("GET", "/api/admin/users?sort=storage_desc", nil), http.StatusForbidden, "forbidden")
}

func TestExplorationFileDefaultQuotaBlocksWriteAndEditWithoutBlockingPlainText(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts(goodAnswer),
		// Turn 1: create seed.txt (11 bytes)
		writeFileStep("w1", "seed.txt", "hello world"),
		texts("seed created"),
		// Turn 2: after seeding usage close to 50MB, write_file (10B) and edit_file (12B) both fail quota,
		// then model replies with plain text.
		writeFileStep("w2", "over.txt", "0123456789"),
		editFileStep("e1", "seed.txt", "hello", "hello!"),
		texts("空间不足，我直接用文字回答你。"),
		// Turn 3: plain-text dialogue still succeeds normally even when near/at quota.
		texts("普通纯文本对话完全正常。"),
	)
	a := aiApp(t, m)
	alice := a.user("alice")
	admin := a.admin()

	_, _, exp := pinnedExploration(t, alice)
	rootTurn := firstTurn(t, alice, exp)
	t1, last1 := ask(t, alice, exp, rootTurn, "create seed")
	if last1.name != "done" {
		t.Fatalf("turn 1 = %+v", last1)
	}

	// Seed a snapshot row bringing alice's total usedBytes to defaultQuotaBytes - 9
	// (existing seed.txt is 11 bytes, plus defaultQuotaBytes - 20 = defaultQuotaBytes - 9).
	seedBytes := defaultQuotaBytes - 20
	conn, err := pgx.Connect(context.Background(), a.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(),
		`INSERT INTO exploration_files (exploration_id, turn_id, path, content, byte_size, op) VALUES ($1, $2, 'big.dat', 'x', $3, 'create')`,
		exp, rootTurn, seedBytes); err != nil {
		t.Fatal(err)
	}

	// Turn 2: both write_file and edit_file exceed the 50MB default quota; neither persists,
	// and the plain-text reply still succeeds.
	t2, last2 := ask(t, alice, exp, idOf(t1), "try write and edit")
	if last2.name != "done" || t2["reply"] != "空间不足，我直接用文字回答你。" {
		t.Fatalf("turn 2 = %+v (%v)", last2, t2)
	}
	if files2, _ := t2["files"].([]any); len(files2) != 0 {
		t.Fatalf("turn 2 files = %v, want empty (blocked by quota)", files2)
	}

	// Verify both tool error responses fed back to the model explain the storage quota limit.
	calls := m.calls()
	writeErrMsg := calls[4].Messages[len(calls[4].Messages)-1].Content
	if !strings.Contains(writeErrMsg, "配额") && !strings.Contains(writeErrMsg, "空间") {
		t.Fatalf("write_file error = %q, want quota error", writeErrMsg)
	}
	editErrMsg := calls[5].Messages[len(calls[5].Messages)-1].Content
	if !strings.Contains(editErrMsg, "配额") && !strings.Contains(editErrMsg, "空间") {
		t.Fatalf("edit_file error = %q, want quota error", editErrMsg)
	}

	// Turn 3: pure plain-text dialogue succeeds normally.
	t3, last3 := ask(t, alice, exp, idOf(t2), "just chat")
	if last3.name != "done" || t3["reply"] != "普通纯文本对话完全正常。" {
		t.Fatalf("turn 3 = %+v (%v)", last3, t3)
	}

	// Admin view confirms usedBytes did not grow.
	wantUsed := int64(seedBytes + len("hello world"))
	users := admin.mustOK(admin.do("GET", "/api/admin/users", nil)).list("users")
	for _, u := range users {
		um := u.(map[string]any)
		if um["username"] == "alice" {
			st := um["storage"].(map[string]any)
			if int64(st["usedBytes"].(float64)) != wantUsed {
				t.Fatalf("alice usedBytes = %v, want %d", st["usedBytes"], wantUsed)
			}
		}
	}
}

func TestAdminOverridesUserExplorationFileQuota(t *testing.T) {
	t.Parallel()
	hundred := strings.Repeat("a", 100)
	m := newScriptedModel(
		texts(goodAnswer),
		// Turn 1 (quota = 50): 100-byte write rejected.
		writeFileStep("w1", "note.md", hundred),
		texts("配额不够，没写成"),
		// Turn 2 (quota = 200): 100-byte write succeeds.
		writeFileStep("w2", "note.md", hundred),
		texts("扩容后写入成功"),
	)
	a := aiApp(t, m)
	alice := a.user("alice")
	admin := a.admin()
	aliceID := userID(t, admin, "alice")

	// Non-admin cannot adjust quota.
	expectError(t, alice.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": 100}), http.StatusForbidden, "forbidden")
	// Negative quota rejected.
	expectError(t, admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": -1}), http.StatusBadRequest, "invalid_quota")
	// Unknown user returns 404.
	expectError(t, admin.do("PUT", "/api/admin/users/9999/exploration-quota", map[string]any{"quotaBytes": 100}), http.StatusNotFound, "user_not_found")

	// Tighten quota to 50 bytes.
	st1 := admin.mustOK(admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": 50})).json()
	if int64(st1["quotaBytes"].(float64)) != 50 || int64(st1["customQuotaBytes"].(float64)) != 50 {
		t.Fatalf("after tighten: %v", st1)
	}

	_, _, exp := pinnedExploration(t, alice)
	t1, last1 := ask(t, alice, exp, firstTurn(t, alice, exp), "write 100 bytes under 50B quota")
	if last1.name != "done" {
		t.Fatalf("turn 1 = %+v", last1)
	}
	if files1, _ := t1["files"].([]any); len(files1) != 0 {
		t.Fatalf("turn 1 files = %v, want empty under 50B quota", files1)
	}

	// Expand quota to 200 bytes; next write succeeds immediately.
	st2 := admin.mustOK(admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": 200})).json()
	if int64(st2["quotaBytes"].(float64)) != 200 {
		t.Fatalf("after expand: %v", st2)
	}
	t2, last2 := ask(t, alice, exp, idOf(t1), "write 100 bytes under 200B quota")
	if last2.name != "done" {
		t.Fatalf("turn 2 = %+v", last2)
	}
	if files2, _ := t2["files"].([]any); len(files2) != 1 {
		t.Fatalf("turn 2 files = %v, want 1 file after expand", files2)
	}

	// Reset quota to default (null).
	st3 := admin.mustOK(admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": nil})).json()
	if int64(st3["quotaBytes"].(float64)) != defaultQuotaBytes || st3["customQuotaBytes"] != nil {
		t.Fatalf("after reset: %v", st3)
	}
	if int64(st3["usedBytes"].(float64)) != 100 {
		t.Fatalf("after reset usedBytes = %v, want 100", st3["usedBytes"])
	}
}

func TestAdminClearsUserExplorationFilesAndUnblocksWrites(t *testing.T) {
	t.Parallel()
	eighty := strings.Repeat("a", 80)
	forty := strings.Repeat("b", 40)
	fifty := strings.Repeat("c", 50)
	m := newScriptedModel(
		texts(goodAnswer),
		// Alice turn 1: write 80 bytes (within 100B quota)
		writeFileStep("w1", "first.txt", eighty),
		texts("first ok"),
		// Bob turn 1: write 50 bytes (must stay untouched)
		texts(goodAnswer),
		writeFileStep("w2", "bob.txt", fifty),
		texts("bob ok"),
		// Alice turn 2: write 40 bytes -> blocked (80 + 40 > 100)
		writeFileStep("w3", "second.txt", forty),
		texts("blocked before clear"),
		// Alice turn 3: after admin clears files, write 40 bytes -> succeeds
		writeFileStep("w4", "second.txt", forty),
		texts("ok after clear"),
	)
	a := aiApp(t, m)
	alice := a.user("alice")
	bob := a.user("bob")
	admin := a.admin()
	aliceID := userID(t, admin, "alice")

	admin.mustOK(admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": 100}))

	_, _, expA := pinnedExploration(t, alice)
	t1, last1 := ask(t, alice, expA, firstTurn(t, alice, expA), "write 80B")
	if last1.name != "done" {
		t.Fatalf("alice turn 1 = %+v", last1)
	}
	_, _, expB := pinnedExploration(t, bob)
	_, lastB := ask(t, bob, expB, firstTurn(t, bob, expB), "bob write 50B")
	if lastB.name != "done" {
		t.Fatalf("bob turn 1 = %+v", lastB)
	}

	// Blocked before clear
	t2, last2 := ask(t, alice, expA, idOf(t1), "write 40B over quota")
	if last2.name != "done" {
		t.Fatalf("alice turn 2 = %+v", last2)
	}
	if files2, _ := t2["files"].([]any); len(files2) != 0 {
		t.Fatalf("alice turn 2 files = %v, want empty before clear", files2)
	}

	// Auth & 404 checks
	expectError(t, alice.do("DELETE", fmt.Sprintf("/api/admin/users/%d/exploration-files", aliceID), nil), http.StatusForbidden, "forbidden")
	expectError(t, admin.do("DELETE", "/api/admin/users/9999/exploration-files", nil), http.StatusNotFound, "user_not_found")

	// Admin clears alice's exploration files
	cleared := admin.mustOK(admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d/exploration-files", aliceID), nil)).json()
	if int(cleared["deletedFiles"].(float64)) != 1 || int64(cleared["freedBytes"].(float64)) != 80 {
		t.Fatalf("clear result = %v, want deletedFiles=1 freedBytes=80", cleared)
	}
	stAfter := cleared["storage"].(map[string]any)
	if int64(stAfter["usedBytes"].(float64)) != 0 || int(stAfter["fileCount"].(float64)) != 0 {
		t.Fatalf("storage after clear = %v, want 0 used & 0 files", stAfter)
	}

	// Alice can write again immediately
	t3, last3 := ask(t, alice, expA, idOf(t2), "write 40B after clear")
	if last3.name != "done" {
		t.Fatalf("alice turn 3 = %+v", last3)
	}
	if files3, _ := t3["files"].([]any); len(files3) != 1 {
		t.Fatalf("alice turn 3 files = %v, want 1 file after clear", files3)
	}

	// Bob's files remain untouched
	users := admin.mustOK(admin.do("GET", "/api/admin/users", nil)).list("users")
	for _, u := range users {
		um := u.(map[string]any)
		if um["username"] == "bob" {
			st := um["storage"].(map[string]any)
			if int64(st["usedBytes"].(float64)) != 50 {
				t.Fatalf("bob usedBytes = %v, want 50 (untouched)", st["usedBytes"])
			}
		}
	}
}

func TestMidRunAdminQuotaReductionTakesEffectImmediately(t *testing.T) {
	t.Parallel()
	forty := strings.Repeat("a", 40)
	var reduceQuota func()

	step2 := writeFileStep("w2", "second.txt", forty)
	step2.before = func() { reduceQuota() }

	m := newScriptedModel(
		texts(goodAnswer),
		writeFileStep("w1", "first.txt", forty),
		step2,
		texts("只写了第一个文件"),
	)
	a := aiApp(t, m)
	alice := a.user("alice")
	admin := a.admin()
	aliceID := userID(t, admin, "alice")

	// Start with 100B quota so first.txt (40B) succeeds, then shrink to 50B mid-run
	// before second.txt (40B) is attempted.
	admin.mustOK(admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": 100}))
	reduceQuota = func() {
		admin.mustOK(admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": 50}))
	}

	_, _, exp := pinnedExploration(t, alice)
	turn, last := ask(t, alice, exp, firstTurn(t, alice, exp), "write two 40B files")
	if last.name != "done" || turn["reply"] != "只写了第一个文件" {
		t.Fatalf("turn = %+v (%v)", last, turn)
	}
	files, _ := turn["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("turn files = %v, want only 1 file after mid-run quota reduction", files)
	}
	if files[0].(map[string]any)["path"] != "first.txt" {
		t.Fatalf("persisted file = %v, want first.txt", files[0])
	}
	calls := m.calls()
	toolErr := calls[3].Messages[len(calls[3].Messages)-1].Content
	if !strings.Contains(toolErr, "配额") && !strings.Contains(toolErr, "空间") {
		t.Fatalf("second write_file tool result = %q, want quota error", toolErr)
	}
}

func TestConcurrentRunsCannotOvershootExplorationQuota(t *testing.T) {
	t.Parallel()
	eighty := strings.Repeat("z", 80)

	// Synchronize both concurrent runs so both execute write_file (80B each)
	// before either run finishes and persists to the DB.
	var writeBarrier sync.WaitGroup
	writeBarrier.Add(2)
	var afterWriteBarrier sync.WaitGroup
	afterWriteBarrier.Add(2)

	makeWriteStep := func(id, name string) step {
		return step{
			stream: func(_ context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				writeBarrier.Done()
				writeBarrier.Wait()
				if err := emit(assistant.Event{
					Kind: assistant.EventToolCall,
					ToolCall: &assistant.ToolCall{
						ID:        id,
						Name:      "write_file",
						Arguments: `{"path":"` + name + `","content":"` + eighty + `"}`,
					},
				}); err != nil {
					return assistant.Result{}, err
				}
				return assistant.Result{Finish: assistant.FinishToolCalls}, nil
			},
		}
	}
	makeReplyStep := func(reply string) step {
		return step{
			stream: func(_ context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				// Wait until BOTH runs have executed write_file in memory before either persists.
				afterWriteBarrier.Done()
				afterWriteBarrier.Wait()
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: reply}); err != nil {
					return assistant.Result{}, err
				}
				return assistant.Result{Finish: assistant.FinishStop}, nil
			},
		}
	}

	m := newScriptedModel(
		texts(goodAnswer),
		texts(goodAnswer),
		makeWriteStep("w1", "a.txt"),
		makeWriteStep("w2", "b.txt"),
		makeReplyStep("run A done"),
		makeReplyStep("run B done"),
	)
	a := aiApp(t, m)
	alice := a.user("alice")
	admin := a.admin()
	aliceID := userID(t, admin, "alice")

	admin.mustOK(admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/exploration-quota", aliceID), map[string]any{"quotaBytes": 100}))

	// Pin two distinct explorations so two concurrent background runs can execute in parallel.
	_, _, exp1 := pinnedExploration(t, alice)
	_, _, exp2 := pinnedExploration(t, alice)
	root1 := firstTurn(t, alice, exp1)
	root2 := firstTurn(t, alice, exp2)

	type outcome struct {
		turn map[string]any
		last sseEvent
	}
	resCh := make(chan outcome, 2)
	go func() {
		turn, last := ask(t, alice, exp1, root1, "write a.txt")
		resCh <- outcome{turn, last}
	}()
	go func() {
		turn, last := ask(t, alice, exp2, root2, "write b.txt")
		resCh <- outcome{turn, last}
	}()

	r1 := <-resCh
	r2 := <-resCh
	if r1.last.name != "done" || r2.last.name != "done" {
		t.Fatalf("concurrent runs = %+v / %+v, want both done", r1.last, r2.last)
	}

	// Verify persisted storage did not overshoot the 100B quota (at most one 80B file persisted).
	users := admin.mustOK(admin.do("GET", "/api/admin/users", nil)).list("users")
	for _, u := range users {
		um := u.(map[string]any)
		if um["username"] == "alice" {
			st := um["storage"].(map[string]any)
			used := int64(st["usedBytes"].(float64))
			if used > 100 {
				t.Fatalf("alice usedBytes = %d, exceeds 100B quota under concurrent runs", used)
			}
			if used != 80 {
				t.Fatalf("alice usedBytes = %d, want 80 (exactly one 80B file persisted)", used)
			}
		}
	}
}
