package lookup

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	placeholderPattern     = regexp.MustCompile(`⟦[a-z]\d+⟧`)
	deeplTagPattern        = regexp.MustCompile(`(?is)<x\b[^>]*\bid\s*=\s*["']?\s*(\d+)\s*["']?[^>]*(?:/>|>\s*</x>)`)
	htmlNotranslatePattern = regexp.MustCompile(`(?is)<span\b[^>]*\bclass\s*=\s*(?:"[^"]*\bnotranslate\b[^"]*"|'[^']*\bnotranslate\b[^']*'|notranslate\b)[^>]*>\s*k\s*(\d+)\s*</span>`)
	youdaoTokenPattern     = regexp.MustCompile(`(?i)(?:[\[【]\s*[\[【]|【)\s*k\s*(\d+)\s*(?:[\]】]\s*[\]】]|】)`)
	rawSpacePlaceholder    = regexp.MustCompile(`⟦\s*([a-zA-Z]\d+)\s*⟧`)
)

func translateBatchProtected(
	ctx context.Context,
	texts []string,
	maxItems int,
	encode func(string) (string, []string),
	send func(context.Context, []string) ([]string, error),
	decode func(string, []string) string,
) ([]string, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	encoded := make([]string, len(texts))
	tokens := make([][]string, len(texts))
	for i, text := range texts {
		encoded[i], tokens[i] = encode(text)
	}
	translated, err := chunkBatch(ctx, encoded, maxItems, send)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(translated))
	for i, s := range translated {
		out[i] = decode(s, tokens[i])
	}
	return out, nil
}

func encodeTagged(text string, tagFor func(idx int) string) (string, []string) {
	matches := placeholderPattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return html.EscapeString(text), nil
	}
	var b strings.Builder
	tokens := make([]string, 0, len(matches))
	at := 0
	for _, m := range matches {
		b.WriteString(html.EscapeString(text[at:m[0]]))
		b.WriteString(tagFor(len(tokens)))
		tokens = append(tokens, text[m[0]:m[1]])
		at = m[1]
	}
	b.WriteString(html.EscapeString(text[at:]))
	return b.String(), tokens
}

func decodeTagged(translated string, tokens []string, tagRe *regexp.Regexp) string {
	locs := tagRe.FindAllStringSubmatchIndex(translated, -1)
	if len(locs) == 0 {
		return html.UnescapeString(translated)
	}
	var b strings.Builder
	at := 0
	for _, loc := range locs {
		b.WriteString(html.UnescapeString(translated[at:loc[0]]))
		idx, err := strconv.Atoi(translated[loc[2]:loc[3]])
		if err == nil && idx >= 0 && idx < len(tokens) {
			b.WriteString(tokens[idx])
		} else {
			b.WriteString(translated[loc[0]:loc[1]])
		}
		at = loc[1]
	}
	b.WriteString(html.UnescapeString(translated[at:]))
	return b.String()
}

func encodeHTMLNotranslate(text string) (string, []string) {
	return encodeTagged(text, func(i int) string {
		return fmt.Sprintf(`<span class="notranslate">K%d</span>`, i)
	})
}

func decodeHTMLNotranslate(translated string, tokens []string) string {
	return decodeTagged(translated, tokens, htmlNotranslatePattern)
}

func encodeOpaque(text string) (string, []string) {
	matches := placeholderPattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text, nil
	}
	var b strings.Builder
	tokens := make([]string, 0, len(matches))
	at := 0
	for _, m := range matches {
		b.WriteString(text[at:m[0]])
		fmt.Fprintf(&b, "[[K%d]]", len(tokens))
		tokens = append(tokens, text[m[0]:m[1]])
		at = m[1]
	}
	b.WriteString(text[at:])
	return b.String(), tokens
}

func decodeOpaque(translated string, tokens []string) string {
	if len(tokens) == 0 {
		return translated
	}
	out := youdaoTokenPattern.ReplaceAllStringFunc(translated, func(m string) string {
		sub := youdaoTokenPattern.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		idx, err := strconv.Atoi(sub[1])
		if err != nil || idx < 0 || idx >= len(tokens) {
			return m
		}
		return tokens[idx]
	})
	return rawSpacePlaceholder.ReplaceAllStringFunc(out, func(m string) string {
		sub := rawSpacePlaceholder.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		cand := "⟦" + strings.ToLower(sub[1]) + "⟧"
		if slices.Contains(tokens, cand) {
			return cand
		}
		return m
	})
}
