package server_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/paper"
	"github.com/Bank5y/keine/internal/server"
)

// TestATextCleanedByAnOlderCleaningIsCleanedAgain: a text cleaned by an
// older cleaning is fetched and cleaned again when the server starts, and
// its translation kept, only a unit now sent otherwise translated again;
// one whose text came out otherwise is kept as it was.
func TestATextCleanedByAnOlderCleaningIsCleanedAgain(t *testing.T) {
	t.Parallel()
	m := newTranslator()
	a := translationApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	other := readyPaper(t, alice, "hep-th/9711200")
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil))
	waitTranslation(t, alice, id, "done")

	// as if cleaned before: a formula's markup otherwise (the text the
	// same), and the other text's words otherwise
	ctx := context.Background()
	asIfBefore(t, a, id, `UPDATE paper_texts SET cleaning = 1, html = replace(html, '<mi>', '<mi mathsize="0.700em">') WHERE paper_id = $1`,
		// and a unit sent otherwise then (a formula shown as its TeX)
		`UPDATE paper_translation_units SET source = jsonb_set(source, '{sentences,0,text}', '"as cleaned before"') WHERE position = 0 AND `+ofPaper)
	asIfBefore(t, a, other, `UPDATE paper_texts SET cleaning = 1, html = replace(html, 'Large', 'Small') WHERE paper_id = $1`)
	a.server.Close()

	second := newTranslator()
	b := a.restart(withModel(second), withMasterKey(masterKey), withBackoff(time.Millisecond), withArxiv(fakeArxiv{extra: sharedPaper}))
	conn, err := pgx.Connect(ctx, b.dbURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	html := func(paperID int) (string, int) {
		var h string
		var cleaning int
		if err := conn.QueryRow(ctx, "SELECT html, cleaning FROM paper_texts WHERE paper_id = $1", paperID).Scan(&h, &cleaning); err != nil {
			t.Fatal(err)
		}
		return h, cleaning
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, c1 := html(id)
		_, c2 := html(other)
		if c1 == paper.Cleaning && c2 == paper.Cleaning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not cleaned again: %d, %d", c1, c2)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if h, _ := html(id); strings.Contains(h, "0.700em") {
		t.Error("the text was not cleaned again")
	}
	if h, _ := html(other); !strings.Contains(h, "Small") {
		t.Error("a text whose words came out otherwise was replaced")
	}
	alice = b.as("alice", "alice-password")
	if tr := waitTranslation(t, alice, id, "done"); tr["done"] != tr["total"] {
		t.Errorf("translation: %v", tr)
	}
	// only the unit sent otherwise, translated again once the text is
	// cleaned again, after the translators started
	if sent := second.sent(); len(sent) != 1 || len(sent[0]) == 0 {
		t.Errorf("translated again: %v, want the one unit", sent)
	}
}

// TestCleaningAgainGoesOnAfterArxivIsOutOfReach: arXiv out of reach stops
// the pass, which goes on a moment later by itself.
func TestCleaningAgainGoesOnAfterArxivIsOutOfReach(t *testing.T) {
	t.Parallel()
	a := newApp(t, withArxiv(fakeArxiv{extra: sharedPaper}))
	alice := a.user("alice")
	id := readyPaper(t, alice, "2401.00002")
	asIfBefore(t, a, id, `UPDATE paper_texts SET cleaning = 1 WHERE paper_id = $1`)
	a.server.Close()

	errs := &htmlErrs{errs: map[string][]error{"2401.00002": {paper.ErrUnavailable}}}
	b := a.restart(withArxiv(fakeArxiv{extra: sharedPaper, htmlErrs: errs}), func(o *server.Options) { o.RecleanRetry = 10 * time.Millisecond })
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, b.dbURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var cleaning int
		if err := conn.QueryRow(ctx, "SELECT cleaning FROM paper_texts WHERE paper_id = $1", id).Scan(&cleaning); err != nil {
			t.Fatal(err)
		}
		if cleaning == paper.Cleaning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not cleaned again after arXiv came back")
		}
		time.Sleep(20 * time.Millisecond)
	}
	errs.mu.Lock()
	defer errs.mu.Unlock()
	if len(errs.errs["2401.00002"]) != 0 {
		t.Error("arXiv was not asked")
	}
}
