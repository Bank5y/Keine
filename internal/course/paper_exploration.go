package course

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/auth"
)

// Explorations sit on a paper as they do on a lesson (#253); the caller
// gives the paper's text as the reader reads it, having checked they may.

// PaperExplorations lists the viewer's explorations on a paper that its
// text holds, in the order they were made.
func (s *Service) PaperExplorations(ctx context.Context, viewer auth.User, paperID int64, text anchor.Text) ([]Exploration, error) {
	return placedExplorations(ctx, s.db, viewer.ID, spot{paperID: paperID}, text)
}

// CheckPaperOverlap returns ErrOverlap when the quote overlaps one of the
// viewer's explorations on the paper, and ErrQuoteNotFound when the text
// does not hold it.
func (s *Service) CheckPaperOverlap(ctx context.Context, viewer auth.User, paperID int64, text anchor.Text, q anchor.Quote, translated string) error {
	r, ok := text.Locate(q)
	if !ok {
		return ErrQuoteNotFound
	}
	return overlapping(ctx, s.db, viewer.ID, spot{paperID: paperID, lang: langOf(translated)}, text, r)
}

// PinPaper keeps an analysis of a paper as one of the viewer's
// explorations, as Pin does on a lesson.
func (s *Service) PinPaper(ctx context.Context, viewer auth.User, paperID int64, text anchor.Text, in Pin) (Exploration, error) {
	if in.Title == "" || in.Concept == "" || utf8.RuneCountInString(in.Title) > maxTitle || utf8.RuneCountInString(in.Concept) > maxConcept ||
		utf8.RuneCountInString(in.Explanation) > maxNote || !validQuote(in.Quote.Exact, in.Quote.Prefix, in.Quote.Suffix) || !ValidTranslated(in.Translated) {
		return Exploration{}, ErrBadInput
	}
	snapshot, err := json.Marshal(in.Snapshot)
	if err != nil {
		return Exploration{}, err
	}
	meta, err := json.Marshal(in.Meta)
	if err != nil {
		return Exploration{}, err
	}
	question, _ := json.Marshal(Question{Attachments: []Attachment{{Kind: AttachSelection, Text: in.Quote.Exact}}})
	r, ok := text.Locate(in.Quote)
	if !ok {
		return Exploration{}, ErrQuoteNotFound
	}
	e := Exploration{Quote: in.Quote.Exact, Prefix: in.Quote.Prefix, Suffix: in.Quote.Suffix, State: ExplorationAttached, Title: in.Title, Concept: in.Concept, Translated: in.Translated, Range: &r}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", viewer.ID); err != nil {
			return err
		}
		if err := overlapping(ctx, tx, viewer.ID, spot{paperID: paperID, lang: langOf(in.Translated)}, text, r); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO explorations (user_id, paper_id, quote, prefix, suffix, title, concept, explanation, snapshot, translated)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id, created_at`,
			viewer.ID, paperID, in.Quote.Exact, in.Quote.Prefix, in.Quote.Suffix, in.Title, in.Concept, in.Explanation, snapshot, in.Translated).Scan(&e.ID, &e.CreatedAt); err != nil {
			return err
		}
		var node int64
		if err := tx.QueryRow(ctx, "INSERT INTO exploration_nodes (exploration_id, kind, name) VALUES ($1, 'main', $2) RETURNING id",
			e.ID, nodeName(in.Quote.Exact)).Scan(&node); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO exploration_turns (node_id, question, reply, meta) VALUES ($1, $2, $3, $4)", node, question, in.Reply, meta)
		return err
	})
	return e, err
}
