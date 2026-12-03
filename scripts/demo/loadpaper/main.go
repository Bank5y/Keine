// Command loadpaper puts a paper's LaTeXML page, cleaned by the working
// tree's cleaner, in the place of the demo's ReAct text, to look at how
// that paper reads (docs/paper-rendering.md). It prints the SQL:
//
//	go run ./scripts/demo/loadpaper PAGE | docker exec -i keine-demo-pg psql -q -U postgres -d keine
//
// scripts/demo/load-paper.sh does that, once the demo has fetched ReAct.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/Bank5y/keine/internal/paper"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: loadpaper PAGE")
		os.Exit(2)
	}
	page, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	doc, err := paper.Clean(page, func(n string) string { return "/missing/" + n })
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	outline, _ := json.Marshal(doc.Outline)
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	// ReAct's text, the first the demo fetches; its translations go, they are ReAct's
	fmt.Printf(`UPDATE paper_texts SET html = %s, outline = %s::jsonb, sentences = %d, marking = %d, cleaning = %d
WHERE paper_id = (SELECT id FROM papers WHERE arxiv_id = '2210.03629') AND owner_id IS NULL;
DELETE FROM paper_translations WHERE text_id IN (SELECT t.id FROM paper_texts t JOIN papers p ON p.id = t.paper_id WHERE p.arxiv_id = '2210.03629');
`, q(doc.HTML), q(string(outline)), doc.Sentences, paper.Marking, paper.Cleaning)
}
