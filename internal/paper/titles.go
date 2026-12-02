package paper

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// A paper's translated title (#288) is made in the background on the
// site's translation model, at the site's cost, for every paper whose
// title has none, or one of an older title.

// TitleRetry is how long a title that failed to translate waits before it
// is tried again.
const TitleRetry = time.Hour

// UntranslatedTitle is a paper whose title is to be translated.
type UntranslatedTitle struct {
	PaperID  int64
	Title    string
	Abstract string
}

// NextTitle is the next paper whose title is to be translated, as of now:
// the earliest added, leaving out those that failed within TitleRetry.
func (s *Service) NextTitle(ctx context.Context, now time.Time) (UntranslatedTitle, bool, error) {
	var u UntranslatedTitle
	err := s.db.QueryRow(ctx, `
		SELECT id, title, abstract FROM papers
		WHERE translated_title_of IS DISTINCT FROM title AND title <> ''
		  AND (title_tried_at IS NULL OR title_tried_at <= $1)
		ORDER BY added_at, id LIMIT 1`, now.Add(-TitleRetry)).Scan(&u.PaperID, &u.Title, &u.Abstract)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, false, nil
	}
	return u, err == nil, err
}

// KeepTitle keeps the translation of the title it was made of; a title
// changed meanwhile is left to be translated again.
func (s *Service) KeepTitle(ctx context.Context, u UntranslatedTitle, translated string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE papers SET translated_title = $3, translated_title_of = $2, title_tried_at = NULL
		WHERE id = $1 AND title = $2`, u.PaperID, u.Title, translated)
	return err
}

// FailTitle notes that translating the title failed at now, so it waits
// TitleRetry before the next try.
func (s *Service) FailTitle(ctx context.Context, u UntranslatedTitle, now time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE papers SET title_tried_at = $2 WHERE id = $1", u.PaperID, now)
	return err
}
