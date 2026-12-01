package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/paper"
	"github.com/Bank5y/keine/internal/server"
)

// translator is a model that translates by rote: each sentence comes back
// as 译 and its text, placeholders kept. answer, when set, answers a call
// instead (its number from 1, and the sentences sent); hold, when set,
// holds a call answer says to hold until it is cancelled.
type translator struct {
	mu       sync.Mutex
	requests [][]paper.SourceSentence
	answer   func(n int, in []paper.SourceSentence) (string, error)
	// usage is what each call reports it used
	usage assistant.Usage
	held  chan struct{}
}

var errHold = errors.New("hold")

func newTranslator() *translator { return &translator{held: make(chan struct{}, 8)} }

func rote(in []paper.SourceSentence) string {
	out := make([]paper.SourceSentence, len(in))
	for i, s := range in {
		out[i] = paper.SourceSentence{ID: s.ID, Text: "译：" + s.Text}
	}
	b, _ := json.Marshal(out)
	return "```json\n" + string(b) + "\n```"
}

func (m *translator) Stream(ctx context.Context, req assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
	if len(req.Tools) == 1 && req.Tools[0].Name == "connection_check" {
		return assistant.Result{Finish: assistant.FinishStop}, nil
	}
	if req.Messages[0].Content != assistant.TranslationPrompt.System {
		return assistant.Result{}, &assistant.Error{Category: assistant.ErrUnavailable, Detail: "not a translation"}
	}
	last := req.Messages[len(req.Messages)-1].Content
	var in []paper.SourceSentence
	if err := json.Unmarshal([]byte(last[strings.Index(last, "## 要翻译的句子\n")+len("## 要翻译的句子\n"):]), &in); err != nil {
		return assistant.Result{}, err
	}
	m.mu.Lock()
	m.requests = append(m.requests, in)
	reply, err := rote(in), error(nil)
	if m.answer != nil {
		reply, err = m.answer(len(m.requests), in)
	}
	m.mu.Unlock()
	if errors.Is(err, errHold) {
		m.held <- struct{}{}
		<-ctx.Done()
		return assistant.Result{}, ctx.Err()
	}
	if err != nil {
		return assistant.Result{}, err
	}
	if err := emit(assistant.Event{Kind: assistant.EventText, Text: reply}); err != nil {
		return assistant.Result{}, err
	}
	return assistant.Result{Finish: assistant.FinishStop, Usage: m.usage}, nil
}

func (m *translator) sent() [][]paper.SourceSentence {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][]paper.SourceSentence(nil), m.requests...)
}

func withBackoff(d time.Duration) appOption {
	return func(o *server.Options) { o.TranslationBackoff = d }
}

// sharedLicence is a paper served with Maldacena's text (ar5iv) under a
// licence that lets its translation be shared.
var sharedPaper = map[string]paper.Meta{"2401.00002": {Title: "Large N", Licence: "http://creativecommons.org/licenses/by/4.0/", Versions: []paper.Version{{N: 1}}}}

// translationApp is an app whose every turn kind, translation too, runs on
// m.
func translationApp(t *testing.T, m *translator) *app {
	t.Helper()
	a := newApp(t, withModel(m), withMasterKey(masterKey), withBackoff(time.Millisecond), withArxiv(fakeArxiv{extra: sharedPaper}))
	mapModel(t, a, map[string]any{"searchRoute": "off"}, false)
	return a
}

func translation(t *testing.T, c *client, id int) map[string]any {
	t.Helper()
	return c.mustOK(c.do("GET", fmt.Sprintf("/api/papers/%d/translation", id), nil)).json()
}

// waitTranslation waits until the reader's translation of the paper is in
// the state, and returns it.
func waitTranslation(t *testing.T, c *client, id int, state string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		tr := translation(t, c, id)["translation"].(map[string]any)
		if tr["state"] == state {
			return tr
		}
		if time.Now().After(deadline) {
			t.Fatalf("translation still %v, want %s", tr, state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// readyPaper adds the paper for c and waits for c's text of it.
func readyPaper(t *testing.T, c *client, input string) int {
	t.Helper()
	id := int(addPaper(t, c, input)["id"].(float64))
	c.do("POST", fmt.Sprintf("/api/papers/%d/text", id), nil)
	waitText(t, c, float64(id), "ready")
	return id
}

func TestASharedTranslationIsEveryReadersAndItsRequesterIsTold(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice, bob := a.user("alice"), a.user("bob")
	id := readyPaper(t, alice, "2401.00002")

	before := translation(t, alice, id)
	if before["translation"].(map[string]any)["state"] != "none" || before["estimate"].(map[string]any)["credits"].(float64) <= 0 {
		t.Fatalf("before: %v", before)
	}
	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusAccepted)
	done := waitTranslation(t, alice, id, "done")
	if done["total"] != done["done"] || done["total"].(float64) == 0 || done["requester"] != true || done["personal"] != false {
		t.Errorf("alice's: %v", done)
	}
	if bobs := waitTranslation(t, bob, id, "done"); bobs["requester"] != false || bobs["done"] != done["done"] || bobs["requestedBy"] != "alice" {
		t.Errorf("bob's: %v", bobs)
	}
	expectError(t, bob.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusConflict, "translation_exists")

	// the sentences went out with their placeholders, batch by batch
	var held bool
	for _, batch := range m.sent() {
		for _, s := range batch {
			held = held || strings.Contains(s.Text, "⟦m1⟧")
		}
	}
	if !held || len(m.sent()) < 2 {
		t.Errorf("%d batches, a formula held: %v", len(m.sent()), held)
	}

	var told bool
	for _, n := range notificationList(t, alice) {
		if n["kind"] == "translation_done" {
			told = fmt.Sprint(n["payload"].(map[string]any)["paperId"]) == fmt.Sprint(id)
		}
	}
	if !told {
		t.Errorf("alice not told: %v", notificationList(t, alice))
	}
	if len(notificationList(t, bob)) != 0 {
		t.Error("bob told")
	}
}

func TestAPersonalTranslationIsItsRequestersAlone(t *testing.T) {
	t.Parallel()
	a := translationApp(t, newTranslator())
	alice, bob := a.user("alice"), a.user("bob")
	id := readyPaper(t, alice, "hep-th/9711200")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	if mine := waitTranslation(t, alice, id, "done"); mine["personal"] != true {
		t.Errorf("alice's: %v", mine)
	}

	readyPaper(t, bob, "hep-th/9711200")
	if bobs := translation(t, bob, id)["translation"].(map[string]any); bobs["state"] != "none" {
		t.Fatalf("bob sees %v", bobs)
	}
	expectStatus(t, bob.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusAccepted)
	waitTranslation(t, bob, id, "done")
}

func TestATranslationGoesOnAfterARestart(t *testing.T) {
	t.Parallel()
	first := newTranslator()
	first.answer = func(n int, in []paper.SourceSentence) (string, error) {
		if n == 1 {
			return rote(in), nil
		}
		return "", errHold
	}
	a := translationApp(t, first)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	<-first.held
	sentBefore := first.sent()[0]
	a.server.Close()

	second := newTranslator()
	b := a.restart(withModel(second), withMasterKey(masterKey), withBackoff(time.Millisecond), withArxiv(fakeArxiv{extra: sharedPaper}))
	alice = b.as("alice", "alice-password")
	done := waitTranslation(t, alice, id, "done")
	if done["total"] != done["done"] {
		t.Errorf("after the restart: %v", done)
	}
	for _, batch := range second.sent() {
		for _, s := range batch {
			if s.ID == sentBefore[0].ID {
				t.Errorf("%s translated again", s.ID)
			}
		}
	}
}

func TestATranslationPausesWhenCreditsRunOutAndGoesOnWhenContinued(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	est := translation(t, alice, id)["estimate"].(map[string]any)["credits"].(float64)

	onPlan(t, a, alice, est/2)
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusPaymentRequired, "credits_insufficient")

	// enough to start; each batch then costs a credit
	onPlan(t, a, alice, est+0.5)
	m.mu.Lock()
	m.usage = assistant.Usage{Input: n64(500_000), Output: n64(0)}
	m.mu.Unlock()
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	paused := waitTranslation(t, alice, id, "paused")
	if paused["paused"] != "credits" || paused["done"].(float64) == 0 || paused["done"] == paused["total"] {
		t.Fatalf("paused: %v", paused)
	}
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/continue", id), nil), http.StatusPaymentRequired, "credits_insufficient")

	onPlan(t, a, alice, nil)
	bob := a.user("bob")
	expectError(t, bob.do("POST", fmt.Sprintf("/api/papers/%d/translation/continue", id), nil), http.StatusForbidden, "not_requester")
	sent := len(m.sent())
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/continue", id), nil))
	if done := waitTranslation(t, alice, id, "done"); done["done"] != done["total"] {
		t.Errorf("continued: %v", done)
	}
	if len(m.sent()) == sent {
		t.Error("nothing sent after continuing")
	}
}

func TestAFailedUnitIsRetriedAtTheCostOfWhoRetriesIt(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	var failing string
	broken := true
	m.answer = func(n int, in []paper.SourceSentence) (string, error) {
		// the first batch fails, every attempt, until the model is fixed
		if n == 1 {
			failing = in[0].ID
		}
		if broken && in[0].ID == failing {
			return "", &assistant.Error{Category: assistant.ErrUnavailable, Detail: "down"}
		}
		return rote(in), nil
	}
	a := translationApp(t, m)
	alice, bob := a.user("alice"), a.user("bob")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	done := waitTranslation(t, alice, id, "done")
	failed := done["failedUnits"].([]any)
	if len(failed) == 0 || done["failed"].(float64) != float64(len(failed)) {
		t.Fatalf("done: %v", done)
	}
	unit := failed[0].(map[string]any)
	if unit["error"] != assistant.CodeProviderError || !strings.HasPrefix(failing, unit["id"].(string)) {
		t.Errorf("failed unit %v, first sent %s", unit, failing)
	}

	runs := len(runsOf(t, a, bob))
	m.mu.Lock()
	broken = false
	m.mu.Unlock()
	bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/translation/units/%s/retry", id, unit["id"]), nil))
	again := waitTranslation(t, bob, id, "done")
	if again["failed"].(float64) != float64(len(failed)-1) {
		t.Errorf("after the retry: %v", again)
	}
	if got := runsOf(t, a, bob); len(got) != runs+1 || got[0].(map[string]any)["kind"] != "translation" {
		t.Errorf("bob's runs: %v", got)
	}
	expectError(t, bob.do("POST", fmt.Sprintf("/api/papers/%d/translation/units/%s/retry", id, unit["id"]), nil), http.StatusNotFound, "no_translation")
}

func TestAUnitWhoseSentencesWillNotAlignIsKeptWhole(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	var merged string
	m.answer = func(n int, in []paper.SourceSentence) (string, error) {
		// the first paragraph of two sentences or more comes back merged
		// into one sentence, every time
		of := func(id string) string {
			if i := strings.LastIndex(id, ".s"); i > 0 {
				return id[:i]
			}
			return id
		}
		var out []paper.SourceSentence
		for i, s := range in {
			if merged == "" && strings.HasSuffix(s.ID, ".s1") && i+1 < len(in) && of(in[i+1].ID) == of(s.ID) {
				merged = of(s.ID)
			}
			if of(s.ID) == merged && len(out) > 0 && of(out[len(out)-1].ID) == merged {
				out[len(out)-1].Text += "译：" + s.Text
				continue
			}
			out = append(out, paper.SourceSentence{ID: s.ID, Text: "译：" + s.Text})
		}
		b, _ := json.Marshal(out)
		return string(b), nil
	}
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	done := waitTranslation(t, alice, id, "done")
	if done["whole"] != 1.0 || done["failed"] != 0.0 || done["done"] != done["total"] {
		t.Errorf("done: %v (merged %s)", done, merged)
	}
}

func TestTheAdminRedoesATranslationAtTheSitesCost(t *testing.T) {
	t.Parallel()
	a := translationApp(t, newTranslator())
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	waitTranslation(t, alice, id, "done")
	runs := len(runsOf(t, a, alice))

	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/redo", id), nil), http.StatusForbidden)
	admin := a.admin()
	expectStatus(t, admin.do("POST", fmt.Sprintf("/api/papers/%d/translation/redo", id), nil), http.StatusAccepted)
	waitTranslation(t, admin, id, "done")
	if got := len(runsOf(t, a, alice)); got != runs {
		t.Errorf("alice charged for the redo: %d runs, had %d", got, runs)
	}
	if n := len(notificationList(t, alice)); n != 1 {
		t.Errorf("alice told %d times", n)
	}
}

func TestNoTranslationWithoutATranslationModel(t *testing.T) {
	t.Parallel()
	a := newApp(t, withModel(newTranslator()), withMasterKey(masterKey), withArxiv(fakeArxiv{extra: sharedPaper}))
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	if est := translation(t, alice, id)["estimate"]; est != nil {
		t.Errorf("estimate %v", est)
	}
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusConflict, "translation_unavailable")
}

// TestTheTranslationIsReadUnitByUnit: each unit's translated sentences as
// markup, its placeholders back as the original markup, with the ids of
// the sentences it translates; a unit still on its way has none.
func TestTheTranslationIsReadUnitByUnit(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice, bob := a.user("alice"), a.user("bob")
	id := readyPaper(t, alice, "2401.00002")
	expectError(t, alice.do("GET", fmt.Sprintf("/api/papers/%d/translation/text", id), nil), http.StatusNotFound, "no_translation")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	waitTranslation(t, alice, id, "done")

	got := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/papers/%d/translation/text", id), nil)).json()
	units := got["units"].([]any)
	if len(units) == 0 || got["translation"].(map[string]any)["state"] != "done" {
		t.Fatalf("got %v", got)
	}
	var formula bool
	for _, x := range units {
		u := x.(map[string]any)
		ss := u["sentences"].([]any)
		if u["state"] != "done" || len(ss) != len(u["source"].([]any)) {
			t.Fatalf("unit %v", u)
		}
		for _, s := range ss {
			h := s.(map[string]any)["html"].(string)
			if !strings.HasPrefix(h, "译：") || strings.Contains(h, "⟦") {
				t.Errorf("%v: %q", s, h)
			}
			formula = formula || strings.Contains(h, "<math")
		}
	}
	if !formula {
		t.Error("no formula restored")
	}
}

// TestOnTheDictionaryPathAPaperIsNotTranslated (#276): the full
// translation needs the AI path.
func TestOnTheDictionaryPathAPaperIsNotTranslated(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	setLookupMode(t, alice, "dict")
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusConflict, "lookup_ai_off")
	setLookupMode(t, alice, "ai")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
}

// TestATextMarkedByAnOlderMarkingIsMarkedAgainAtStart: a text marked by an
// older sentence marking is marked again when the server starts; its
// translation keeps what is sent as before, and translates again, at the
// site's cost and without telling its requester again, a unit that changed.
func TestATextMarkedByAnOlderMarkingIsMarkedAgainAtStart(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	done := waitTranslation(t, alice, id, "done")
	told := len(notificationList(t, alice))

	// as if marked before: the first unit sent otherwise then
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, a.dbURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	var unit string
	for _, q := range []string{
		"UPDATE paper_texts SET marking = 1 WHERE paper_id = $1",
		`UPDATE paper_translation_units SET source = jsonb_set(source, '{sentences,0,text}', '"as marked before"')
			WHERE position = 0 AND translation_id IN (SELECT r.id FROM paper_translations r JOIN paper_texts x ON x.id = r.text_id WHERE x.paper_id = $1)`,
	} {
		if _, err := conn.Exec(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.QueryRow(ctx, `SELECT unit_id FROM paper_translation_units u JOIN paper_translations r ON r.id = u.translation_id
		JOIN paper_texts x ON x.id = r.text_id WHERE x.paper_id = $1 AND position = 0`, id).Scan(&unit); err != nil {
		t.Fatal(err)
	}
	conn.Close(ctx)
	a.server.Close()

	second := newTranslator()
	b := a.restart(withModel(second), withMasterKey(masterKey), withBackoff(time.Millisecond), withArxiv(fakeArxiv{extra: sharedPaper}))
	alice = b.as("alice", "alice-password")
	again := waitTranslation(t, alice, id, "done")
	if again["total"] != done["total"] || again["done"] != done["total"] {
		t.Errorf("after: %v, before: %v", again, done)
	}
	sent := second.sent()
	if len(sent) != 1 || len(sent[0]) == 0 || !strings.HasPrefix(sent[0][0].ID, unit) {
		t.Errorf("translated again: %v, want only %s", sent, unit)
	}
	if n := len(notificationList(t, alice)); n != told {
		t.Errorf("told again: %d notifications, were %d", n, told)
	}
	var marking int
	conn, err = pgx.Connect(ctx, b.dbURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	if err := conn.QueryRow(ctx, "SELECT marking FROM paper_texts WHERE paper_id = $1", id).Scan(&marking); err != nil || marking != paper.Marking {
		t.Errorf("marking %d, %v", marking, err)
	}
}

// asIfBefore runs queries on the paper's translation's rows ($1 the
// paper), as if they had been made before a change.
func asIfBefore(t *testing.T, a *app, id int, queries ...string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, a.dbURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	for _, q := range queries {
		if _, err := conn.Exec(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
}

const ofPaper = "translation_id IN (SELECT r.id FROM paper_translations r JOIN paper_texts x ON x.id = r.text_id WHERE x.paper_id = $1)"

// TestATranslationByAnOlderPromptIsOfferedToUpdate: units translated with
// an older version of the translation prompt are only counted as outdated,
// with what updating them would cost; updated, at the reader's cost, they
// are translated again and the requester is not told again.
func TestATranslationByAnOlderPromptIsOfferedToUpdate(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	done := waitTranslation(t, alice, id, "done")
	if done["outdated"] != 0.0 {
		t.Fatalf("outdated at once: %v", done)
	}
	told := len(notificationList(t, alice))
	batches := len(m.sent())

	asIfBefore(t, a, id, "UPDATE paper_translation_units SET prompt = 'paper-translation-0' WHERE position < 2 AND "+ofPaper)
	shown := translation(t, alice, id)
	st := shown["translation"].(map[string]any)
	if st["state"] != "done" || st["outdated"] != 2.0 || shown["estimate"] == nil {
		t.Fatalf("with two outdated: %v", shown)
	}
	if len(m.sent()) != batches {
		t.Error("translated again unasked")
	}

	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/update", id), nil), http.StatusAccepted)
	again := waitTranslation(t, alice, id, "done")
	if again["outdated"] != 0.0 || again["done"] != done["done"] {
		t.Errorf("updated: %v", again)
	}
	var sent int
	for _, b := range m.sent()[batches:] {
		sent += len(b)
	}
	if sent == 0 {
		t.Error("nothing translated again")
	}
	if n := len(notificationList(t, alice)); n != told {
		t.Errorf("told again: %d, were %d", n, told)
	}
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/update", id), nil), http.StatusNotFound, "no_translation")
}

// TestATranslationByOlderUnitRulesIsPutInStepAtStart: a translation whose
// units follow older unit rules is put in step when the server starts:
// what is sent as before is kept, what changed translated again.
func TestATranslationByOlderUnitRulesIsPutInStepAtStart(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	done := waitTranslation(t, alice, id, "done")
	asIfBefore(t, a, id,
		"UPDATE paper_translations SET units = 0 WHERE id IN (SELECT r.id FROM paper_translations r JOIN paper_texts x ON x.id = r.text_id WHERE x.paper_id = $1)",
		`UPDATE paper_translation_units SET source = jsonb_set(source, '{sentences,0,text}', '"sent otherwise"') WHERE position = 1 AND `+ofPaper)
	a.server.Close()

	second := newTranslator()
	b := a.restart(withModel(second), withMasterKey(masterKey), withBackoff(time.Millisecond), withArxiv(fakeArxiv{extra: sharedPaper}))
	alice = b.as("alice", "alice-password")
	again := waitTranslation(t, alice, id, "done")
	if again["done"] != done["done"] {
		t.Errorf("after: %v", again)
	}
	if sent := second.sent(); len(sent) != 1 {
		t.Errorf("translated again: %v, want the one unit", sent)
	}
}

// textUnits are the units of the reader's translation of the paper, as
// the translated views read them.
func textUnits(t *testing.T, c *client, id int) []map[string]any {
	t.Helper()
	got := c.mustOK(c.do("GET", fmt.Sprintf("/api/papers/%d/translation/text", id), nil)).json()
	var out []map[string]any
	for _, x := range got["units"].([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

// translatingUnits are the units shown as being translated, and the state
// of each.
func translatingUnits(t *testing.T, c *client, id int) (map[string]bool, map[string]string) {
	t.Helper()
	on, states := map[string]bool{}, map[string]string{}
	for _, u := range textUnits(t, c, id) {
		states[u["id"].(string)] = u["state"].(string)
		if u["translating"] == true {
			on[u["id"].(string)] = true
		}
	}
	return on, states
}

// sentUnits are the units whose sentences a batch sent.
func sentUnits(t *testing.T, c *client, id int, batch []paper.SourceSentence) map[string]bool {
	t.Helper()
	sent := map[string]bool{}
	for _, b := range batch {
		sent[b.ID] = true
	}
	want := map[string]bool{}
	for _, u := range textUnits(t, c, id) {
		for _, s := range u["source"].([]any) {
			if sent[s.(string)] {
				want[u["id"].(string)] = true
			}
		}
	}
	return want
}

// TestTheUnitsOnTheirWayAreShownAsBeingTranslated: while a batch is with
// the model, its units read as being translated; those done and those
// still waiting do not.
func TestTheUnitsOnTheirWayAreShownAsBeingTranslated(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	m.answer = func(n int, in []paper.SourceSentence) (string, error) {
		if n == 1 {
			return rote(in), nil
		}
		return "", errHold
	}
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	<-m.held

	want := sentUnits(t, alice, id, m.sent()[1])
	on, states := translatingUnits(t, alice, id)
	if len(want) == 0 || len(on) != len(want) {
		t.Fatalf("translating %v, want %v", on, want)
	}
	var waiting bool
	for u, st := range states {
		if on[u] != want[u] {
			t.Errorf("%s (%s) translating %v", u, st, on[u])
		}
		if on[u] && st != "pending" {
			t.Errorf("%s translating but %s", u, st)
		}
		waiting = waiting || st == "pending" && !on[u]
	}
	if !waiting {
		t.Error("no unit left waiting")
	}
}

// TestAUnitBeingUpdatedReadsAsItWasAndAsBeingTranslated: a unit
// translated again for 更新译文 keeps its old translation while it is on
// its way.
func TestAUnitBeingUpdatedReadsAsItWasAndAsBeingTranslated(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	waitTranslation(t, alice, id, "done")
	batches := len(m.sent())
	asIfBefore(t, a, id, "UPDATE paper_translation_units SET prompt = 'paper-translation-0' WHERE position < 2 AND "+ofPaper)
	m.mu.Lock()
	m.answer = func(int, []paper.SourceSentence) (string, error) { return "", errHold }
	m.mu.Unlock()

	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/update", id), nil), http.StatusAccepted)
	<-m.held
	want := sentUnits(t, alice, id, m.sent()[batches])
	on, states := translatingUnits(t, alice, id)
	if len(want) == 0 || len(on) != len(want) {
		t.Fatalf("translating %v, want %v", on, want)
	}
	for u := range want {
		if !on[u] || states[u] != "done" {
			t.Errorf("%s: translating %v, %s", u, on[u], states[u])
		}
	}
}
