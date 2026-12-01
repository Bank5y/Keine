package course

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/auth"
)

// Annotations sit on a paper as they do on a lesson (#241); the caller
// gives the paper's text as the reader reads it, having checked they may.

// PaperAnnotations lists the viewer's annotations on a paper, in the order
// they were made, each located in its text.
func (s *Service) PaperAnnotations(ctx context.Context, viewer auth.User, paperID int64, text anchor.Text) ([]Annotation, error) {
	rows, err := s.db.Query(ctx, "SELECT "+annotationColumns+` FROM annotations
		WHERE user_id = $1 AND paper_id = $2 ORDER BY created_at, id`, viewer.ID, paperID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Annotation{}
	for rows.Next() {
		var a Annotation
		if err := scanAnnotation(rows, &a); err != nil {
			return nil, err
		}
		locate(text, &a)
		out = append(out, a)
	}
	return out, rows.Err()
}

// AnnotatePaper saves an annotation on a paper; the quote must be in its
// text.
func (s *Service) AnnotatePaper(ctx context.Context, viewer auth.User, paperID int64, text anchor.Text, in NewAnnotation) (Annotation, error) {
	color, err := AnnotationStyle{Style: in.Style, Color: in.Color}.color()
	if err != nil {
		return Annotation{}, err
	}
	if !validQuote(in.Quote, in.Prefix, in.Suffix) {
		return Annotation{}, ErrBadInput
	}
	var note *string
	if strings.TrimSpace(in.Note) != "" {
		if utf8.RuneCountInString(in.Note) > maxNote {
			return Annotation{}, ErrBadInput
		}
		note = &in.Note
	}
	translated := strings.TrimSpace(in.Translated)
	if !ValidTranslated(translated) {
		return Annotation{}, ErrBadInput
	}
	a := Annotation{Quote: in.Quote, Prefix: in.Prefix, Suffix: in.Suffix, State: AnnotationAttached}
	if locate(text, &a); a.Range == nil {
		return Annotation{}, ErrQuoteNotFound
	}
	err = scanAnnotation(s.db.QueryRow(ctx, `
		INSERT INTO annotations (user_id, paper_id, style, color, quote, prefix, suffix, note, translated)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING `+annotationColumns,
		viewer.ID, paperID, in.Style, color, in.Quote, in.Prefix, in.Suffix, note, translated), &a)
	return a, err
}
