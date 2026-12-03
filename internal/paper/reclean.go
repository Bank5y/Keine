package paper

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Cleaning is the version of the cleaning (Clean) a text is cleaned by. A
// text is frozen once fetched (ADR 0018), but when the cleaning keeps more
// of what the paper shows, a text cleaned by an older one is fetched again
// and cleaned anew, and taken only if its text and images come out the
// same, so its annotations, reading position and sentences stay where they
// were: 2 keeps a background the paper sets (a \rowcolor), draws a formula
// LaTeXML only could not parse and drops the paper's math size
// (Coordination Avoidance's tables and appendix); 3 sets each equation
// table in a box that scrolls it (its appendix's equations scrolled up and
// down, squeezed).
const Cleaning = 3

// RecleanNext cleans again the next text cleaned by an older cleaning:
// its page fetched again, the same version from the same source. It tells
// whether there was one; arXiv out of reach ends the pass (ErrUnavailable),
// to try again the next time the fetcher runs.
func (s *Service) RecleanNext(ctx context.Context) (bool, error) {
	var id, paperID int64
	var arxivID, source, stored string
	var version int
	err := s.db.QueryRow(ctx, `
		SELECT t.id, t.paper_id, p.arxiv_id, COALESCE(t.version, p.version), t.source, t.html
		FROM paper_texts t JOIN papers p ON p.id = t.paper_id
		WHERE t.state = 'ready' AND t.cleaning < $1 ORDER BY t.id LIMIT 1`, Cleaning).
		Scan(&id, &paperID, &arxivID, &version, &source, &stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	page, err := s.source.HTML(ctx, arxivID, version)
	if errors.Is(err, ErrUnavailable) || ctx.Err() != nil {
		return false, err
	}
	var doc Doc
	if err == nil && page.From == source {
		doc, err = Clean(page.Body, func(name string) string { return FileURL(paperID, id, name) })
	}
	if err != nil || page.From != source || !readsAlike(stored, doc.HTML) {
		// kept as it was: cleaned by the cleaning now, as far as it goes
		_, err := s.db.Exec(ctx, "UPDATE paper_texts SET cleaning = $2 WHERE id = $1", id, Cleaning)
		return true, err
	}
	return true, s.replaceText(ctx, id, doc, true)
}

// readsAlike tells whether two cleanings of a text read alike, as annotations
// quote it, and show the same images.
func readsAlike(a, b string) bool {
	return TextOf(a) == TextOf(b) && slices.Equal(images(a), images(b))
}

// images are the addresses of a text's images, in order.
func images(stored string) []string {
	root, err := html.Parse(strings.NewReader(stored))
	if err != nil {
		return nil
	}
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Img {
			out = append(out, attr(n, "src"))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}
