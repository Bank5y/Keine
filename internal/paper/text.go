package paper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/storage"
)

// ErrNoText is a text the reader cannot read: not fetched (yet), not to
// be had, or not theirs.
var ErrNoText = errors.New("no text to read")

// TextState is where a reader's text of a paper stands. Absent: a
// personal copy the reader has not asked for.
type TextState string

const (
	TextAbsent   TextState = "absent"
	TextQueued   TextState = "queued"
	TextFetching TextState = "fetching"
	TextReady    TextState = "ready"
	TextNone     TextState = "none"
	TextFailed   TextState = "failed"
)

// TextStatus is the reader's text of a paper as its card shows it.
type TextStatus struct {
	State TextState `json:"state"`
	// Source is arxiv or ar5iv once fetched.
	Source  string `json:"source,omitempty"`
	Version int    `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
	// Personal: the text is the reader's own copy (ADR 0017).
	Personal bool `json:"personal"`
}

// Text is a paper's text for the reader.
type Text struct {
	ID      int64     `json:"id"`
	PaperID int64     `json:"paperId"`
	Source  string    `json:"source"`
	Version int       `json:"version,omitempty"`
	HTML    string    `json:"html"`
	Outline []Section `json:"outline"`
}

// owner is whose text of the paper a reader reads: nil for the shared one.
func owner(sharing Sharing, userID int64) *int64 {
	if sharing == Personal {
		return &userID
	}
	return nil
}

func (s *Service) sharing(ctx context.Context, paperID int64) (Sharing, error) {
	var licence string
	err := s.db.QueryRow(ctx, "SELECT licence FROM papers WHERE id = $1", paperID).Scan(&licence)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return SharingOf(licence), err
}

// TextStatus tells where the reader's text of the paper stands.
func (s *Service) TextStatus(ctx context.Context, userID, paperID int64) (TextStatus, error) {
	sh, err := s.sharing(ctx, paperID)
	if err != nil {
		return TextStatus{}, err
	}
	st := TextStatus{State: TextAbsent, Personal: sh == Personal}
	var version *int
	err = s.db.QueryRow(ctx, `SELECT state, source, version, error FROM paper_texts
		WHERE paper_id = $1 AND owner_id IS NOT DISTINCT FROM $2`, paperID, owner(sh, userID)).Scan(&st.State, &st.Source, &version, &st.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if version != nil {
		st.Version = *version
	}
	return st, err
}

// RequestText asks for the reader's text of the paper: their personal
// copy, or the shared text, fetched again if it failed. It tells whether
// there is anything new to fetch.
func (s *Service) RequestText(ctx context.Context, userID, paperID int64) (bool, error) {
	sh, err := s.sharing(ctx, paperID)
	if err != nil {
		return false, err
	}
	tag, err := s.db.Exec(ctx, `
		WITH retried AS (
			UPDATE paper_texts SET state = 'queued', error = '', updated_at = now()
			WHERE paper_id = $1 AND owner_id IS NOT DISTINCT FROM $2 AND state = 'failed'
			RETURNING id)
		INSERT INTO paper_texts (paper_id, owner_id)
		SELECT $1, $2 WHERE NOT EXISTS (SELECT 1 FROM paper_texts WHERE paper_id = $1 AND owner_id IS NOT DISTINCT FROM $2)
		ON CONFLICT DO NOTHING`, paperID, owner(sh, userID))
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		return true, nil
	}
	var queued bool
	err = s.db.QueryRow(ctx, `SELECT state = 'queued' FROM paper_texts WHERE paper_id = $1 AND owner_id IS NOT DISTINCT FROM $2`,
		paperID, owner(sh, userID)).Scan(&queued)
	return queued, err
}

// ReadText is the reader's text of the paper, once it is ready.
func (s *Service) ReadText(ctx context.Context, userID, paperID int64) (Text, error) {
	sh, err := s.sharing(ctx, paperID)
	if err != nil {
		return Text{}, err
	}
	t := Text{PaperID: paperID}
	var version *int
	var outline []byte
	err = s.db.QueryRow(ctx, `SELECT id, source, version, html, outline FROM paper_texts
		WHERE paper_id = $1 AND owner_id IS NOT DISTINCT FROM $2 AND state = 'ready'`, paperID, owner(sh, userID)).
		Scan(&t.ID, &t.Source, &version, &t.HTML, &outline)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNoText
	}
	if err != nil {
		return t, err
	}
	if version != nil {
		t.Version = *version
	}
	err = json.Unmarshal(outline, &t.Outline)
	return t, err
}

// textPrefix holds the files of a text.
func textPrefix(paperID, textID int64) string { return fmt.Sprintf("papers/%d/%d/", paperID, textID) }

// FileURL is where a reader's browser loads a stored image of a text from.
func FileURL(paperID, textID int64, name string) string {
	return fmt.Sprintf("/api/papers/%d/texts/%d/files/%s", paperID, textID, name)
}

// File opens a stored image of a text the reader may read.
func (s *Service) File(ctx context.Context, files storage.Store, userID, paperID, textID int64, name string) (io.ReadCloser, error) {
	sh, err := s.sharing(ctx, paperID)
	if err != nil {
		return nil, err
	}
	var ok bool
	err = s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM paper_texts WHERE id = $1 AND paper_id = $2
		AND owner_id IS NOT DISTINCT FROM $3 AND state = 'ready')`, textID, paperID, owner(sh, userID)).Scan(&ok)
	if err != nil {
		return nil, err
	}
	if !ok || strings.ContainsAny(name, "/\\") || name == "" || name[0] == '.' {
		return nil, ErrNoText
	}
	rc, err := files.Get(ctx, textPrefix(paperID, textID)+name)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, ErrNoText
	}
	return rc, err
}

// ResumeFetches puts back in the queue the texts a stopped server was
// fetching.
func (s *Service) ResumeFetches(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "UPDATE paper_texts SET state = 'queued' WHERE state = 'fetching'")
	return err
}

// FetchNext fetches the next text in the queue, its images into files. It
// tells whether there was one.
func (s *Service) FetchNext(ctx context.Context, files storage.Store) (bool, error) {
	var textID, paperID int64
	var arxivID string
	var version int
	err := s.db.QueryRow(ctx, `
		UPDATE paper_texts t SET state = 'fetching', updated_at = now()
		FROM papers p
		WHERE t.id = (SELECT id FROM paper_texts WHERE state = 'queued' ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		  AND p.id = t.paper_id
		RETURNING t.id, t.paper_id, p.arxiv_id, p.version`).Scan(&textID, &paperID, &arxivID, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = s.fetch(ctx, files, textID, paperID, arxivID, version)
	switch {
	case ctx.Err() != nil: // stopping: the next start fetches it again
	case errors.Is(err, ErrNoHTML):
		_, err = s.db.Exec(ctx, "UPDATE paper_texts SET state = 'none', updated_at = now() WHERE id = $1", textID)
	case err != nil:
		slog.Warn("paper text not fetched", "paper", arxivID, "err", err)
		_, err = s.db.Exec(ctx, "UPDATE paper_texts SET state = 'failed', error = $2, updated_at = now() WHERE id = $1", textID, fetchError(err))
	}
	return true, err
}

// fetchError says why a fetch failed, for the card.
func fetchError(err error) string {
	switch {
	case errors.Is(err, ErrUnavailable):
		return "暂时连不上 arXiv"
	case errors.Is(err, ErrNoDocument):
		return "arXiv 返回的页面里没有论文正文"
	}
	return "处理正文时出错"
}

func (s *Service) fetch(ctx context.Context, files storage.Store, textID, paperID int64, arxivID string, version int) error {
	page, err := s.source.HTML(ctx, arxivID, version)
	if err != nil {
		return err
	}
	doc, err := Clean(page.Body, func(name string) string { return FileURL(paperID, textID, name) })
	if err != nil {
		return err
	}
	base, err := url.Parse(page.Base)
	if err != nil {
		return err
	}
	for _, a := range doc.Assets {
		ref, err := url.Parse(a.Src)
		if err != nil {
			continue
		}
		// an image the page points at elsewhere is not fetched
		at := base.ResolveReference(ref)
		if at.Host != base.Host {
			continue
		}
		b, err := s.source.Asset(ctx, at.String())
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Warn("paper image not fetched", "paper", arxivID, "image", at.String(), "err", err)
			continue
		}
		if err := files.Put(ctx, textPrefix(paperID, textID)+a.Name, bytes.NewReader(b), int64(len(b))); err != nil {
			return err
		}
	}
	outline, err := json.Marshal(doc.Outline)
	if err != nil {
		return err
	}
	var v *int
	if page.From == "arxiv" {
		v = &version
	}
	_, err = s.db.Exec(ctx, `UPDATE paper_texts SET state = 'ready', source = $2, version = $3, html = $4, outline = $5,
		sentences = $6, marking = $8, cleaning = $9, error = '', updated_at = $7 WHERE id = $1`,
		textID, page.From, v, doc.HTML, outline, doc.Sentences, time.Now(), Marking, Cleaning)
	return err
}
