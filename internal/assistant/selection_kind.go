package assistant

import "strings"

// SelectionKind is what a selection is (#233), which decides how its
// analysis is written and whether it searches the web first: an entity
// with an identity of its own, an analogy or name the course made up, a
// technical term with a general meaning the lesson puts to use, or none
// of these it can tell.
type SelectionKind string

const (
	// KindStandalone: a name with an identity of its own outside the
	// course (a company, a person, a product, a software project), which
	// is searched first when the model can search.
	KindStandalone SelectionKind = "standalone"
	// KindContextual: an analogy or name the course made up, explained in
	// the lesson's terms and never searched.
	KindContextual SelectionKind = "contextual"
	// KindHybrid: a technical term with a general meaning, which the
	// lesson puts to use.
	KindHybrid SelectionKind = "hybrid"
	// KindUnknown: none the model could tell, written as a hybrid.
	KindUnknown SelectionKind = "unknown"
)

// kindNames are the Chinese names of the kinds, which a model writes now
// and then in place of the English ones.
var kindNames = map[SelectionKind]string{
	KindStandalone: "独立实体",
	KindContextual: "上下文概念",
	KindHybrid:     "兼具",
	KindUnknown:    "未知",
}

// KindOf reads a kind as the model wrote it, by its English or Chinese
// name; anything else, or nothing, is unknown.
func KindOf(s string) SelectionKind {
	s = strings.ToLower(strings.TrimSpace(s))
	for k, name := range kindNames {
		if s == string(k) || s == name {
			return k
		}
	}
	return KindUnknown
}
