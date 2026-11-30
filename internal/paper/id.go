// Package paper keeps the paper library: arXiv papers, parallel to courses
// (ADR 0016). A paper is known by its arXiv identifier without a version;
// its metadata is one copy for the whole site.
package paper

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// ErrBadID is a reader's input that names no arXiv paper.
var ErrBadID = errors.New("not an arXiv identifier")

var (
	// 2210.03629, 2210.03629v3; four digits after the dot until 2014-12
	newID = regexp.MustCompile(`^(\d{4}\.\d{4,5})(v\d+)?$`)
	// hep-th/9711200, math.AG/0601001, cs/0112017v2
	oldID = regexp.MustCompile(`^([a-z]+(?:-[a-z]+)*(?:\.[A-Z]{2})?/\d{7})(v\d+)?$`)
)

// ParseID finds the arXiv identifier, without its version, in what a
// reader typed: an identifier (with or without "arXiv:" and a version) or
// an arxiv.org or ar5iv address of the abstract, the PDF or the HTML.
func ParseID(input string) (string, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", ErrBadID
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "arxiv.org/") || strings.HasPrefix(s, "www.arxiv.org/") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil || !arxivHost(u.Hostname()) {
			return "", ErrBadID
		}
		p := strings.Trim(u.Path, "/")
		kind, rest, ok := strings.Cut(p, "/")
		if !ok {
			return "", ErrBadID
		}
		switch kind {
		case "abs", "html", "pdf":
		default:
			return "", ErrBadID
		}
		s = strings.TrimSuffix(rest, ".pdf")
	}
	if len(s) > 6 && strings.EqualFold(s[:6], "arxiv:") {
		s = s[6:]
	}
	if m := newID.FindStringSubmatch(s); m != nil {
		return m[1], nil
	}
	if m := oldID.FindStringSubmatch(s); m != nil {
		return m[1], nil
	}
	return "", ErrBadID
}

func arxivHost(h string) bool {
	switch strings.ToLower(h) {
	case "arxiv.org", "www.arxiv.org", "export.arxiv.org", "ar5iv.org", "ar5iv.labs.arxiv.org":
		return true
	}
	return false
}
