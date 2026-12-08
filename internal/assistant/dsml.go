package assistant

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// DeepSeek V3.2 / V4 / V4.1-Flash serialize native tool calls in DSML (DeepSeek
// Markup Language) using full-width or ASCII pipes:
//   <｜DSML｜function_calls>, <｜DSML｜tool_calls>, <｜｜DSML｜｜ calls>,
//   <｜｜DSML｜｜ invoke name="...">, <｜DSML｜parameter ...>
// When a serving engine disables its tool parser (e.g. tool_choice="none" with
// prior tool history, or a proxy/parser mismatch), raw DSML leaks into text.

var (
	// dsmlOpenPrefixRe matches a complete DSML opening tag at the start of s,
	// capturing the optional tag name (calls, function_calls, tool_calls, invoke, ...).
	dsmlOpenPrefixRe = regexp.MustCompile(`(?i)^<\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}\s*([a-z_]*)(?:\s[^>]*)?>`)

	// dsmlTagRe matches any DSML opening or closing tag anywhere in s.
	dsmlTagRe = regexp.MustCompile(`(?i)</?\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}\s*[a-z_]*(?:\s[^>]*)?>`)

	// dsmlContainerBlockRe strips complete container blocks (function_calls / tool_calls / calls).
	dsmlContainerBlockRe = regexp.MustCompile(`(?is)<\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}\s*(?:function_calls|tool_calls|calls)\b[^>]*>.*?</\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}\s*(?:function_calls|tool_calls|calls)\s*>`)

	// dsmlInvokeBlockRe strips standalone invoke blocks when the outer wrapper was omitted.
	dsmlInvokeBlockRe = regexp.MustCompile(`(?is)<\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}\s*invoke\b[^>]*>.*?</\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}\s*invoke\s*>`)

	// dsmlUnclosedTailRe strips a truncated/unclosed DSML block starting at a DSML opener through EOF.
	dsmlUnclosedTailRe = regexp.MustCompile(`(?is)<\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}[\s\S]*$`)

	// dsmlAnyCloseRe matches a closing DSML tag and captures its tag name.
	dsmlAnyCloseRe = regexp.MustCompile(`(?i)</\s*(?:｜|\|){1,2}\s*DSML\s*(?:｜|\|){1,2}\s*([a-z_]*)\s*>`)

	excessiveNewlinesRe = regexp.MustCompile(`\n{3,}`)
)

const dsmlMaxOpenTagLen = 96

// StripDSML removes raw DeepSeek DSML tool-call markup outside fenced code
// blocks. Non-DSML text is returned unchanged with found=false.
func StripDSML(s string) (string, bool) {
	if !dsmlTagRe.MatchString(s) {
		return s, false
	}
	// Preserve fenced code blocks so genuine explanations of DSML syntax stay intact.
	parts := splitCodeFences(s)
	found := false
	var b strings.Builder
	for _, p := range parts {
		if p.fenced {
			b.WriteString(p.text)
			continue
		}
		seg := p.text
		if !dsmlTagRe.MatchString(seg) {
			b.WriteString(seg)
			continue
		}
		found = true
		seg = dsmlContainerBlockRe.ReplaceAllString(seg, "")
		seg = dsmlInvokeBlockRe.ReplaceAllString(seg, "")
		seg = dsmlUnclosedTailRe.ReplaceAllString(seg, "")
		seg = dsmlTagRe.ReplaceAllString(seg, "")
		b.WriteString(seg)
	}
	if !found {
		return s, false
	}
	cleaned := excessiveNewlinesRe.ReplaceAllString(b.String(), "\n\n")
	cleaned = strings.TrimSpace(cleaned)
	return cleaned, true
}

type fencePart struct {
	text   string
	fenced bool
}

func splitCodeFences(s string) []fencePart {
	var out []fencePart
	var cur strings.Builder
	inFence := false
	var fenceChar byte
	fenceLen := 0

	flush := func() {
		if cur.Len() > 0 {
			out = append(out, fencePart{text: cur.String(), fenced: inFence})
			cur.Reset()
		}
	}

	pos := 0
	for pos < len(s) {
		nl := strings.IndexByte(s[pos:], '\n')
		var line string
		if nl < 0 {
			line = s[pos:]
			pos = len(s)
		} else {
			line = s[pos : pos+nl+1]
			pos += nl + 1
		}
		fc, fl := detectFenceLine(line)
		if !inFence {
			if fl >= 3 {
				flush()
				inFence = true
				fenceChar, fenceLen = fc, fl
				cur.WriteString(line)
				continue
			}
			cur.WriteString(line)
		} else {
			cur.WriteString(line)
			if fc == fenceChar && fl >= fenceLen && strings.TrimSpace(line[leadingSpaces(line)+fl:]) == "" {
				flush()
				inFence = false
				fenceChar, fenceLen = 0, 0
			}
		}
	}
	flush()
	return out
}

func leadingSpaces(line string) int {
	n := 0
	for n < len(line) && n < 3 && line[n] == ' ' {
		n++
	}
	return n
}

func detectFenceLine(line string) (byte, int) {
	i := leadingSpaces(line)
	if i >= len(line) {
		return 0, 0
	}
	ch := line[i]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	if j-i < 3 {
		return 0, 0
	}
	return ch, j - i
}

// dsmlStreamFilter suppresses leaked DSML tool-call blocks on streaming plain
// text before they reach the reader. Normal text streams with zero buffering;
// only an incomplete `<｜DSML｜...` opener at a chunk boundary is briefly held.
type dsmlStreamFilter struct {
	hold    string
	inDSML  bool
	dsmlTag string // expected closing tag name (e.g. "calls", "invoke")
	dsmlBuf strings.Builder
	sawDSML bool

	// Lightweight line-start code-fence tracker so examples inside ``` fences
	// are not filtered.
	atLineStart bool
	linePrefix  strings.Builder
	inFence     bool
	fenceChar   byte
	fenceLen    int
}

func newDSMLStreamFilter() *dsmlStreamFilter {
	return &dsmlStreamFilter{atLineStart: true}
}

func (f *dsmlStreamFilter) Feed(chunk string) string {
	if chunk == "" {
		return ""
	}
	buf := f.hold + chunk
	f.hold = ""

	var out strings.Builder
	i := 0
	for i < len(buf) {
		if f.inDSML {
			f.dsmlBuf.WriteString(buf[i:])
			i = len(buf)
			rest, closed := f.consumeDSMLClose()
			if !closed {
				break
			}
			buf = rest
			i = 0
			continue
		}

		if f.inFence {
			// Inside a fenced code block: pass everything through while watching for closing fence.
			nl := strings.IndexByte(buf[i:], '\n')
			if nl < 0 {
				seg := buf[i:]
				out.WriteString(seg)
				f.advanceFenceState(seg)
				break
			}
			seg := buf[i : i+nl+1]
			out.WriteString(seg)
			f.advanceFenceState(seg)
			i += nl + 1
			continue
		}

		// Outside code fence: look for '<' or newline (for fence detection).
		lt := strings.IndexByte(buf[i:], '<')
		if lt < 0 {
			seg := buf[i:]
			out.WriteString(seg)
			f.advanceFenceState(seg)
			break
		}
		if lt > 0 {
			seg := buf[i : i+lt]
			out.WriteString(seg)
			f.advanceFenceState(seg)
			i += lt
			if f.inFence {
				continue
			}
		}

		rem := buf[i:]
		if m := dsmlOpenPrefixRe.FindStringSubmatchIndex(rem); m != nil {
			tag := strings.ToLower(rem[m[2]:m[3]])
			f.sawDSML = true
			if isDSMLContainerTag(tag) {
				f.inDSML = true
				f.dsmlTag = tag
				f.dsmlBuf.Reset()
			}
			i += m[1]
			continue
		}
		if couldBeDSMLOpenerPrefix(rem) {
			f.hold = rem
			break
		}
		// Ordinary '<' (HTML, comparison, etc.): emit and move past it.
		out.WriteByte('<')
		f.advanceFenceState("<")
		i++
	}
	return out.String()
}

func (f *dsmlStreamFilter) Flush() string {
	if f.inDSML {
		f.dsmlBuf.Reset()
		f.inDSML = false
		return ""
	}
	if f.hold == "" {
		return ""
	}
	rem := f.hold
	f.hold = ""
	if dsmlOpenPrefixRe.MatchString(rem) || dsmlTagRe.MatchString(rem) {
		f.sawDSML = true
		return ""
	}
	return rem
}

func (f *dsmlStreamFilter) SawDSML() bool { return f.sawDSML }

func (f *dsmlStreamFilter) consumeDSMLClose() (string, bool) {
	s := f.dsmlBuf.String()
	locs := dsmlAnyCloseRe.FindAllStringSubmatchIndex(s, -1)
	for _, m := range locs {
		tag := strings.ToLower(s[m[2]:m[3]])
		if tag == f.dsmlTag || f.dsmlTag == "" {
			rest := s[m[1]:]
			f.dsmlBuf.Reset()
			f.inDSML = false
			f.dsmlTag = ""
			return rest, true
		}
	}
	// Bound memory if an unclosed DSML leak runs long; keep enough tail to match the closing tag.
	if f.dsmlBuf.Len() > 256 {
		tail := s[len(s)-128:]
		// Avoid splitting a UTF-8 rune when trimming the tail.
		for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
			tail = tail[1:]
		}
		f.dsmlBuf.Reset()
		f.dsmlBuf.WriteString(tail)
	}
	return "", false
}

func (f *dsmlStreamFilter) advanceFenceState(s string) {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b == '\n' {
			line := f.linePrefix.String()
			f.linePrefix.Reset()
			f.checkFenceLine(line)
			f.atLineStart = true
			continue
		}
		if f.atLineStart {
			if f.linePrefix.Len() < 32 {
				f.linePrefix.WriteByte(b)
			}
			// Opening fence takes effect as soon as 3 backticks/tildes appear at line start.
			if !f.inFence {
				if fc, fl := detectFenceLine(f.linePrefix.String()); fl >= 3 {
					f.inFence = true
					f.fenceChar, f.fenceLen = fc, fl
				}
			}
		}
	}
}

func (f *dsmlStreamFilter) checkFenceLine(line string) {
	if !f.inFence {
		if fc, fl := detectFenceLine(line); fl >= 3 {
			f.inFence = true
			f.fenceChar, f.fenceLen = fc, fl
		}
		return
	}
	fc, fl := detectFenceLine(line)
	if fc == f.fenceChar && fl >= f.fenceLen && strings.TrimSpace(line[leadingSpaces(line)+fl:]) == "" {
		f.inFence = false
		f.fenceChar, f.fenceLen = 0, 0
	}
}

func isDSMLContainerTag(tag string) bool {
	switch tag {
	case "calls", "function_calls", "tool_calls", "invoke":
		return true
	}
	return false
}

// couldBeDSMLOpenerPrefix reports whether s (starting with '<') could still
// grow into a DSML opener tag when more bytes arrive.
func couldBeDSMLOpenerPrefix(s string) bool {
	if len(s) == 0 || s[0] != '<' || len(s) > dsmlMaxOpenTagLen {
		return false
	}
	// If '>' already appeared and dsmlOpenPrefixRe didn't match, it's not a DSML opener.
	if strings.IndexByte(s, '>') >= 0 || strings.IndexByte(s, '\n') >= 0 {
		return false
	}
	// Walk past '<' and optional spaces.
	rest := s[1:]
	for len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t') {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return true
	}
	// Expect 1 or 2 pipes ('|' or full-width '｜' = 0xEF 0xBC 0x9C? No, U+FF5C = 0xEF 0xBD 0x9C).
	const fwPipe = "｜"
	pipes := 0
	for pipes < 2 && len(rest) > 0 {
		if rest[0] == '|' {
			rest = rest[1:]
			pipes++
			continue
		}
		if strings.HasPrefix(rest, fwPipe) {
			rest = rest[len(fwPipe):]
			pipes++
			continue
		}
		// Partial UTF-8 prefix of full-width pipe '｜' (bytes: 0xEF, 0xBD, 0x9C).
		if strings.HasPrefix(fwPipe, rest) {
			return true
		}
		break
	}
	if pipes == 0 {
		return false
	}
	for len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t') {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return true
	}
	// Expect "DSML" (case-insensitive) or a prefix of "DSML".
	upper := strings.ToUpper(rest)
	if len(upper) < 4 {
		return strings.HasPrefix("DSML", upper)
	}
	if !strings.HasPrefix(upper, "DSML") {
		return false
	}
	// After "<｜DSML", wait until closing '>' arrives (bounded by dsmlMaxOpenTagLen).
	return true
}
