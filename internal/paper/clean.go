package paper

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// ErrNoDocument is a page that holds no LaTeXML document: not a paper's
// HTML at all.
var ErrNoDocument = errors.New("no LaTeXML document in the page")

// Doc is a paper's text as Keine keeps it (ADR 0018): the LaTeXML
// document cleaned down to an allow list, its sentences marked, its
// images renamed to files Keine stores.
type Doc struct {
	HTML    string
	Outline []Section
	// Assets are the images the text shows, by the address the page gave
	// (relative to the page) and the name Keine stores them under.
	Assets []Asset
	// Sentences counts the sentences marked.
	Sentences int
}

// Section is an entry of the section outline: a section (or a chapter,
// an appendix, the bibliography) and its subsections.
type Section struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Number   string    `json:"number,omitempty"`
	Title    string    `json:"title"`
	Children []Section `json:"children,omitempty"`
}

type Asset struct {
	Src  string
	Name string
}

// Clean turns a LaTeXML page into a Doc. src names a stored image for
// the text: the address the reader's browser loads it from.
func Clean(page []byte, src func(name string) string) (Doc, error) {
	root, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return Doc{}, err
	}
	article := find(root, func(n *html.Node) bool { return n.DataAtom == atom.Article && hasClass(n, "ltx_document") })
	if article == nil {
		return Doc{}, ErrNoDocument
	}
	var doc Doc
	article.Attr = []html.Attribute{{Key: "class", Val: ltxClasses(attr(article, "class"))}}
	sanitize(article)
	markConversionErrors(article)
	wrapEquations(article)
	doc.Assets = renameAssets(article, src)
	wrapLooseParagraphs(article)
	doc.Sentences = markSentences(article)
	doc.Outline = outline(article)
	var b strings.Builder
	if err := html.Render(&b, article); err != nil {
		return Doc{}, err
	}
	doc.HTML = b.String()
	return doc, nil
}

func find(n *html.Node, ok func(*html.Node) bool) *html.Node {
	if n.Type == html.ElementNode && ok(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, ok); f != nil {
			return f
		}
	}
	return nil
}

func each(n *html.Node, f func(*html.Node)) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode {
			f(c)
		}
		c = next
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *html.Node, key, val string) {
	for i, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func hasClass(n *html.Node, c string) bool {
	for _, x := range strings.Fields(attr(n, "class")) {
		if x == c {
			return true
		}
	}
	return false
}

// --- allow list ---

// dropped elements go with all they hold.
var dropped = map[string]bool{
	"script": true, "style": true, "nav": true, "button": true, "form": true, "input": true, "select": true,
	"textarea": true, "iframe": true, "embed": true, "noscript": true, "link": true, "meta": true,
	"template": true, "audio": true, "video": true, "canvas": true, "foreignObject": true, "annotation-xml": true,
}

// htmlTags are kept; any other HTML element gives way to what it holds.
var htmlTags = map[string]bool{
	"section": true, "div": true, "span": true, "p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true,
	"h6": true, "a": true, "em": true, "strong": true, "b": true, "i": true, "u": true, "s": true, "sup": true,
	"sub": true, "small": true, "cite": true, "br": true, "hr": true, "figure": true, "figcaption": true, "img": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "td": true, "th": true, "caption": true,
	"colgroup": true, "col": true, "ul": true, "ol": true, "li": true, "dl": true, "dt": true, "dd": true,
	"blockquote": true, "pre": true, "code": true, "article": true, "tt": true, "abbr": true,
}

var htmlAttrs = map[string]bool{"id": true, "class": true, "colspan": true, "rowspan": true, "title": true, "alt": true, "width": true, "height": true}

var mathAttrs = map[string]bool{
	"id": true, "class": true, "display": true, "alttext": true, "mathvariant": true, "stretchy": true, "fence": true,
	"separator": true, "lspace": true, "rspace": true, "accent": true, "accentunder": true, "columnalign": true,
	"rowalign": true, "rowspacing": true, "columnspacing": true, "encoding": true, "displaystyle": true,
	"scriptlevel": true, "linethickness": true, "minsize": true, "maxsize": true, "largeop": true,
	"movablelimits": true, "form": true, "symmetric": true, "notation": true, "width": true, "depth": true,
	"height": true, "voffset": true, "intent": true, "mathsize": true, "rowlines": true, "columnlines": true,
	"frame": true, "framespacing": true, "equalrows": true, "equalcolumns": true, "align": true,
}

var svgAttrs = map[string]bool{
	"id": true, "class": true, "viewbox": true, "width": true, "height": true, "d": true, "x": true, "y": true,
	"x1": true, "x2": true, "y1": true, "y2": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true,
	"points": true, "fill": true, "stroke": true, "stroke-width": true, "stroke-dasharray": true,
	"stroke-linecap": true, "stroke-linejoin": true, "transform": true, "font-size": true, "font-family": true,
	"font-weight": true, "font-style": true, "text-anchor": true, "opacity": true, "fill-opacity": true,
	"stroke-opacity": true, "version": true, "dx": true, "dy": true, "overflow": true,
}

var svgTags = map[string]bool{
	"svg": true, "g": true, "path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true,
	"polygon": true, "text": true, "tspan": true, "defs": true, "clippath": true, "use": false,
}

// sanitize keeps what the allow list keeps under n, in place.
func sanitize(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case html.CommentNode, html.DoctypeNode:
			n.RemoveChild(c)
		case html.ElementNode:
			sanitizeElement(n, c)
		}
		c = next
	}
}

func sanitizeElement(parent, c *html.Node) {
	tag := c.Data
	if dropped[tag] || hasClass(c, "ltx_TOC") || hasClass(c, "ltx_page_navbar") || hasClass(c, "ltx_page_footer") {
		parent.RemoveChild(c)
		return
	}
	if c.DataAtom == atom.Object && hasClass(c, "ltx_graphics") { // an SVG figure: shown as an image, never run
		img := &html.Node{Type: html.ElementNode, Data: "img", DataAtom: atom.Img}
		for _, a := range c.Attr {
			if a.Key == "data" {
				img.Attr = append(img.Attr, html.Attribute{Key: "src", Val: a.Val})
			} else {
				img.Attr = append(img.Attr, a)
			}
		}
		parent.InsertBefore(img, c)
		parent.RemoveChild(c)
		c = img
		tag = "img"
	}
	var keep map[string]bool
	switch c.Namespace {
	case "math":
		keep = mathAttrs
	case "svg":
		if !svgTags[strings.ToLower(tag)] {
			parent.RemoveChild(c)
			return
		}
		keep = svgAttrs
	default:
		if !htmlTags[tag] {
			unwrap(parent, c)
			return
		}
		keep = htmlAttrs
	}
	attrs := c.Attr[:0]
	for _, a := range c.Attr {
		k := strings.ToLower(a.Key)
		switch {
		case a.Namespace != "" || strings.HasPrefix(k, "on"):
		case k == "class":
			if cls := ltxClasses(a.Val); cls != "" {
				attrs = append(attrs, html.Attribute{Key: "class", Val: cls})
			}
		case k == "href" && tag == "a":
			if safeHref(a.Val) {
				attrs = append(attrs, a)
			}
		case k == "src" && tag == "img":
			attrs = append(attrs, a)
		case k == "style" && c.Namespace == "":
			if st := keptStyle(a.Val, inheritedBackground(parent)); st != "" {
				attrs = append(attrs, html.Attribute{Key: "style", Val: st})
			}
		case c.Namespace == "math" && k == "mathsize":
			// the paper's size (\footnotesize in an appendix): gone, as the
			// text's own font-size is, or a formula would be smaller than the
			// words around it
		case c.Namespace == "math" && (k == "minsize" || k == "maxsize") && belowOne(a.Val):
		case keep[k]:
			attrs = append(attrs, a)
		}
	}
	c.Attr = attrs
	sanitize(c)
}

// markConversionErrors shows what LaTeXML could not convert for what it
// is: a formula it could not draw as its TeX, a macro it did not know with
// a note saying so. A formula LaTeXML only could not parse (an unbalanced
// bracket, as Coordination Avoidance's appendix has) is drawn all the
// same, as LaTeXML set it; one holding an error (a macro it did not know)
// shows its TeX. In any formula drawn, the OPEN and CLOSE LaTeXML puts for
// a bracket its TeX does not balance go.
func markConversionErrors(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode {
			switch {
			case c.Data == "math" && (!hasClass(c, "ltx_math_unparsed") || !holdsError(c)):
				dropFencePlaceholders(c)
			case c.Data == "math":
				code := &html.Node{Type: html.ElementNode, Data: "code", DataAtom: atom.Code,
					Attr: []html.Attribute{{Key: "class", Val: "ltx_tex"}, {Key: "title", Val: "此处公式转换失败，显示 TeX 原文"}}}
				code.AppendChild(&html.Node{Type: html.TextNode, Data: "$" + attr(c, "alttext") + "$"})
				n.InsertBefore(code, c)
				n.RemoveChild(c)
			case hasClass(c, "ltx_ERROR"):
				setAttr(c, "title", "此处转换失败")
			default:
				markConversionErrors(c)
			}
		}
		c = next
	}
}

// wrapEquations puts each equation LaTeXML sets as a table (a numbered
// one, an align) in a box of its own, div.ltx_eqn_scroll: the table stays
// as wide as the column, centring the formula and its number at the right,
// and the box scrolls it sideways when it is wider (a phone). A table
// scrolling itself would have to be a block, and its rows would shrink to
// a table of their own at the left.
func wrapEquations(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if c.DataAtom == atom.Table && (hasClass(c, "ltx_equation") || hasClass(c, "ltx_equationgroup")) &&
			n.DataAtom != atom.P && n.DataAtom != atom.Span && !hasClass(n, "ltx_eqn_scroll") {
			box := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div, Attr: []html.Attribute{{Key: "class", Val: "ltx_eqn_scroll"}}}
			n.InsertBefore(box, c)
			n.RemoveChild(c)
			box.AppendChild(c)
			c = box
			continue
		}
		wrapEquations(c)
	}
}

// holdsError tells whether a formula holds what LaTeXML could not convert.
func holdsError(m *html.Node) bool {
	return find(m, func(n *html.Node) bool { return n.Data == "merror" || hasClass(n, "ltx_ERROR") }) != nil
}

// dropFencePlaceholders takes out of a formula the OPEN and CLOSE LaTeXML
// writes for a bracket its TeX does not balance: the paper shows none.
func dropFencePlaceholders(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode {
			if t := c.FirstChild; c.Data == "mo" && attr(c, "fence") == "true" && t != nil && t == c.LastChild &&
				t.Type == html.TextNode && (t.Data == "OPEN" || t.Data == "CLOSE") {
				n.RemoveChild(c)
			} else {
				dropFencePlaceholders(c)
			}
		}
		c = next
	}
}

// unwrap puts c's children where c was.
func unwrap(parent, c *html.Node) {
	for k := c.FirstChild; k != nil; {
		next := k.NextSibling
		c.RemoveChild(k)
		parent.InsertBefore(k, c)
		if k.Type == html.ElementNode {
			sanitizeElement(parent, k)
		} else if k.Type == html.CommentNode {
			parent.RemoveChild(k)
		}
		k = next
	}
	parent.RemoveChild(c)
}

func ltxClasses(v string) string {
	var out []string
	for _, c := range strings.Fields(v) {
		if strings.HasPrefix(c, "ltx_") {
			out = append(out, c)
		}
	}
	return strings.Join(out, " ")
}

func safeHref(v string) bool {
	v = strings.TrimSpace(v)
	l := strings.ToLower(v)
	return strings.HasPrefix(v, "#") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")
}

// renameAssets gives every image of the text a stored name and points it
// there; images inline as data stay as they are.
func renameAssets(article *html.Node, src func(string) string) []Asset {
	var assets []Asset
	names := map[string]string{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Img && n.Namespace == "" {
			from := strings.TrimSpace(attr(n, "src"))
			switch {
			case strings.HasPrefix(from, "data:image/") && !strings.HasPrefix(from, "data:image/svg"):
			case from == "" || strings.HasPrefix(from, "data:") || strings.Contains(from, "://") && !strings.HasPrefix(from, "https://"):
				setAttr(n, "src", "")
			default:
				name, ok := names[from]
				if !ok {
					ext := strings.ToLower(path.Ext(strings.SplitN(from, "?", 2)[0]))
					switch ext {
					case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp":
					default:
						ext = ".png"
					}
					name = fmt.Sprintf("img%d%s", len(assets)+1, ext)
					names[from] = name
					assets = append(assets, Asset{Src: from, Name: name})
				}
				setAttr(n, "src", src(name))
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(article)
	return assets
}

// wrapLooseParagraphs puts each run of paragraphs that sit straight in the
// document, outside every section (a PRL-style paper, or one with no
// sections at all), into a section of its own, 正文.
func wrapLooseParagraphs(article *html.Node) {
	if find(article, func(n *html.Node) bool { return n.DataAtom == atom.Section }) == nil {
		wrapWhole(article)
		return
	}
	var run []*html.Node
	n := 0
	flush := func() {
		if len(run) == 0 || !hasProse(run) {
			run = nil
			return
		}
		n++
		id := "body"
		if n > 1 {
			id = fmt.Sprintf("body%d", n)
		}
		sec := &html.Node{Type: html.ElementNode, Data: "section", DataAtom: atom.Section,
			Attr: []html.Attribute{{Key: "id", Val: id}, {Key: "class", Val: "ltx_section ltx_body"}}}
		article.InsertBefore(sec, run[0])
		for _, p := range run {
			article.RemoveChild(p)
			sec.AppendChild(p)
		}
		run = nil
	}
	for c := article.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.ElementNode && (hasClass(c, "ltx_para") || c.DataAtom == atom.Figure || hasClass(c, "ltx_equation")):
			run = append(run, c)
		case c.Type == html.TextNode && strings.TrimSpace(c.Data) == "":
		default:
			flush()
		}
	}
	flush()
}

// wrapWhole puts a document without sections, past its title, authors and
// abstract, into one section: the text is read as a whole.
func wrapWhole(article *html.Node) {
	var first *html.Node
	for c := article.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && !hasClass(c, "ltx_title") && !hasClass(c, "ltx_authors") && !hasClass(c, "ltx_abstract") && !hasClass(c, "ltx_dates") {
			first = c
			break
		}
	}
	if first == nil {
		return
	}
	sec := &html.Node{Type: html.ElementNode, Data: "section", DataAtom: atom.Section,
		Attr: []html.Attribute{{Key: "id", Val: "body"}, {Key: "class", Val: "ltx_section ltx_body"}}}
	article.InsertBefore(sec, first)
	for c := first; c != nil; {
		next := c.NextSibling
		article.RemoveChild(c)
		sec.AppendChild(c)
		c = next
	}
}

// hasProse tells whether the nodes hold a paragraph of text, not just a
// rule or an empty table the template left.
func hasProse(nodes []*html.Node) bool {
	for _, n := range nodes {
		if p := find(n, func(c *html.Node) bool { return c.DataAtom == atom.P && strings.TrimSpace(PlainText(c)) != "" }); p != nil {
			return true
		}
	}
	return false
}

// outline is the section outline of the document: two levels, sections
// (chapters in a book) and their subsections, in the order of the text,
// the abstract first.
func outline(article *html.Node) []Section {
	var out []Section
	if a := find(article, func(n *html.Node) bool { return hasClass(n, "ltx_abstract") }); a != nil {
		id := attr(a, "id")
		if id == "" {
			id = "abstract"
			setAttr(a, "id", id)
		}
		out = append(out, Section{ID: id, Kind: "abstract", Title: "摘要"})
	}
	top := "ltx_section"
	if find(article, func(n *html.Node) bool { return n.DataAtom == atom.Section && hasClass(n, "ltx_chapter") }) != nil {
		top = "ltx_chapter"
	}
	kinds := map[string]string{"ltx_chapter": "chapter", "ltx_section": "section", "ltx_appendix": "appendix",
		"ltx_bibliography": "bibliography", "ltx_subsection": "subsection"}
	firstLevel := func(n *html.Node) bool {
		return hasClass(n, top) || hasClass(n, "ltx_appendix") || hasClass(n, "ltx_bibliography") ||
			(top == "ltx_chapter" && hasClass(n, "ltx_section") && !inside(n, "ltx_chapter"))
	}
	second := "ltx_subsection"
	if top == "ltx_chapter" {
		second = "ltx_section"
	}
	var walk func(n *html.Node, parent *Section)
	walk = func(n *html.Node, parent *Section) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			if c.DataAtom == atom.Section {
				switch {
				case parent == nil && firstLevel(c):
					s := entry(c, kinds)
					walk(c, &s)
					out = append(out, s)
					continue
				case parent != nil && hasClass(c, second):
					s := entry(c, kinds)
					s.Kind = "subsection"
					parent.Children = append(parent.Children, s)
					continue
				}
			}
			walk(c, parent)
		}
	}
	walk(article, nil)
	return out
}

func inside(n *html.Node, class string) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && hasClass(p, class) {
			return true
		}
	}
	return false
}

func entry(sec *html.Node, kinds map[string]string) Section {
	s := Section{ID: attr(sec, "id")}
	for class, kind := range kinds {
		if hasClass(sec, class) {
			s.Kind = kind
		}
	}
	if hasClass(sec, "ltx_body") {
		s.Kind, s.Title = "body", "正文"
	}
	var h *html.Node
	for c := sec.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && hasClass(c, "ltx_title") {
			h = c
			break
		}
	}
	if h == nil {
		if s.Title == "" && s.Kind == "bibliography" {
			s.Title = "参考文献"
		}
		return s
	}
	var tag, title strings.Builder
	for c := h.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && hasClass(c, "ltx_tag") {
			tag.WriteString(PlainText(c))
			continue
		}
		title.WriteString(PlainText(c))
	}
	s.Number = strings.TrimSpace(tag.String())
	s.Title = strings.Join(strings.Fields(title.String()), " ")
	if s.Kind == "bibliography" && (s.Title == "" || strings.EqualFold(s.Title, "References") || strings.EqualFold(s.Title, "Bibliography")) {
		s.Title = "参考文献"
	}
	return s
}

// PlainText is the text of n as a reader would quote it: a formula is its
// TeX between dollars, a footnote is left out.
func PlainText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			b.WriteString(n.Data)
			return
		case n.Type != html.ElementNode:
		case n.Data == "math":
			if tex := attr(n, "alttext"); tex != "" {
				b.WriteString("$" + tex + "$")
				return
			}
		case hasClass(n, "ltx_note"):
			return
		case n.Data == "annotation":
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// TextOf is the text of a stored paper text as annotations quote it (see
// PlainText).
func TextOf(stored string) string {
	root, err := html.Parse(strings.NewReader(stored))
	if err != nil {
		return ""
	}
	return PlainText(root)
}

// keptStyle is what Keine keeps of an element's style (the one inline
// style it keeps), in LaTeXML's own custom properties, which the reader's
// style sheet draws:
//   - the colour the paper gives its text (--ltx-fg-color, or color), when
//     it has a hue: a paper's green ✓ and red ✗ say something (Reflexion).
//     A grey goes: black in the paper, it would vanish on a dark page;
//   - the colour it puts behind it (--ltx-bg-color, or background-color:
//     a \rowcolor, a \colorbox), unless the element is inside one of the
//     same (LaTeXML sets a row's on its cells' text too). A grey is kept as
//     a shade (--ltx-bg-shade, how much darker than white, at most 30%), so
//     a dark page shades it lighter, as Coordination Avoidance's tables
//     mark their ℐ-confluent rows; a colour as itself.
//
// inherited is the background the element is inside, as keptStyle gave it.
func keptStyle(style, inherited string) string {
	fg, bg := "", ""
	for _, decl := range strings.Split(style, ";") {
		k, v, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "--ltx-fg-color", "color":
			fg = strings.ToLower(strings.TrimSpace(v))
		case "--ltx-bg-color", "background-color":
			bg = strings.ToLower(strings.TrimSpace(v))
		}
	}
	var out []string
	if rgb, ok := hexColour(fg); ok && hasHue(rgb) {
		out = append(out, "--ltx-fg-color:"+hex6(rgb))
	}
	if b := background(bg); b != "" && b != inherited {
		out = append(out, b)
	}
	return strings.Join(out, ";")
}

// background is a background colour as keptStyle keeps it, or "": white
// (the page's), or not a hex colour.
func background(col string) string {
	rgb, ok := hexColour(col)
	if !ok {
		return ""
	}
	if hasHue(rgb) {
		return "--ltx-bg-color:" + hex6(rgb)
	}
	shade := min((255-(rgb[0]+rgb[1]+rgb[2])/3)*100/255, 30)
	if shade == 0 {
		return ""
	}
	return "--ltx-bg-shade:" + strconv.Itoa(shade) + "%"
}

// inheritedBackground is the background n is inside, as keptStyle kept
// it: n and its ancestors are cleaned before what they hold.
func inheritedBackground(n *html.Node) string {
	for ; n != nil; n = n.Parent {
		if n.Type != html.ElementNode {
			continue
		}
		for _, decl := range strings.Split(attr(n, "style"), ";") {
			if strings.HasPrefix(decl, "--ltx-bg-") {
				return decl
			}
		}
	}
	return ""
}

// hexColour reads #rgb or #rrggbb.
func hexColour(col string) ([3]int, bool) {
	var rgb [3]int
	if len(col) == 4 && col[0] == '#' {
		col = string([]byte{'#', col[1], col[1], col[2], col[2], col[3], col[3]})
	}
	if len(col) != 7 || col[0] != '#' {
		return rgb, false
	}
	for i := range rgb {
		v, err := strconv.ParseUint(col[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return rgb, false
		}
		rgb[i] = int(v)
	}
	return rgb, true
}

func hasHue(rgb [3]int) bool {
	return max(rgb[0], rgb[1], rgb[2])-min(rgb[0], rgb[1], rgb[2]) >= 48
}

func hex6(rgb [3]int) string { return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]) }

// belowOne tells whether a MathML size is a relative one under 1 (0.7em,
// 70%): the paper's smaller face, not a \big bracket.
func belowOne(v string) bool {
	v = strings.TrimSpace(v)
	num, scale := strings.TrimSuffix(v, "em"), 1.0
	if strings.HasSuffix(v, "%") {
		num, scale = strings.TrimSuffix(v, "%"), 100
	} else if num == v {
		return false
	}
	f, err := strconv.ParseFloat(num, 64)
	return err == nil && f/scale < 1
}
