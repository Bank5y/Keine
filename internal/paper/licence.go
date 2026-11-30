package paper

import (
	"regexp"
	"strings"
)

// Sharing is how far a paper's text and translation may be shared, which
// its licence decides (ADR 0017).
type Sharing string

const (
	// SharedAll: one copy of the text and of the full translation serves
	// every reader (CC0, CC BY, BY-SA, BY-NC, BY-NC-SA).
	SharedAll Sharing = "shared"
	// SharedBody: the text is shared, but a translation is an adaptation
	// the licence forbids handing out, so it stays its reader's (BY-ND,
	// BY-NC-ND).
	SharedBody Sharing = "shared_body"
	// Personal: each reader fetches their own copy of the text, for their
	// personal use only (arXiv's non-exclusive licence, the assumed licence
	// of old papers, a licence not recognised).
	Personal Sharing = "personal"
)

var ccLicence = regexp.MustCompile(`creativecommons\.org/licenses/(by(?:-nc)?(?:-sa|-nd)?)/`)

// SharingOf tells how a paper under the licence at url may be shared.
func SharingOf(url string) Sharing {
	u := strings.ToLower(url)
	if strings.Contains(u, "creativecommons.org/publicdomain/zero/") {
		return SharedAll
	}
	m := ccLicence.FindStringSubmatch(u)
	if m == nil {
		return Personal
	}
	if strings.HasSuffix(m[1], "-nd") {
		return SharedBody
	}
	return SharedAll
}

// LicenceName is a short name of the licence at url, for the card.
func LicenceName(url string) string {
	u := strings.ToLower(url)
	switch {
	case u == "":
		return "arXiv 默认许可"
	case strings.Contains(u, "creativecommons.org/publicdomain/zero/"):
		return "CC0 1.0"
	case strings.Contains(u, "arxiv.org/licenses/nonexclusive-distrib/"):
		return "arXiv 非独占分发许可"
	case strings.Contains(u, "arxiv.org/licenses/assumed-1991-2003/"):
		return "arXiv 默认许可（1991–2003）"
	}
	if m := ccLicence.FindStringSubmatch(u); m != nil {
		v := ""
		if i := strings.Index(u, m[0]); i >= 0 {
			v = strings.Trim(strings.SplitN(u[i+len(m[0]):], "/", 2)[0], " ")
		}
		name := "CC " + strings.ToUpper(m[1])
		if v != "" {
			name += " " + v
		}
		return name
	}
	return url
}
