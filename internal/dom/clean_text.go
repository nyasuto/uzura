package dom

import (
	"slices"
	"strings"
)

// skipTextTags are elements that browsers do not show.
var skipTextTags = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
	"template": true,
	"datalist": true,
}

// blockTags are elements whose content starts and ends a line. Style sheets
// are not read, so the defaults of browsers have to do.
var blockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true,
	"body": true, "caption": true, "center": true, "dd": true,
	"details": true, "dialog": true, "div": true, "dl": true, "dt": true,
	"fieldset": true, "figcaption": true, "figure": true, "footer": true,
	"form": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"h5": true, "h6": true, "head": true, "header": true, "hgroup": true,
	"hr": true, "legend": true, "li": true, "main": true, "menu": true,
	"nav": true, "ol": true, "p": true, "pre": true, "search": true,
	"section": true, "summary": true, "table": true, "title": true,
	"tr": true, "ul": true,
}

// CleanTextContent returns the text of a node roughly as a browser shows it:
// one line per block, tabs between table cells, and no other white space than
// single spaces, except in <pre> and <textarea>. It leaves out script, style
// and hidden elements and those with one of the names in skip, and shortens
// each <select> to its chosen options (see SelectSummary).
func CleanTextContent(n Node, skip ...string) string {
	w := &textWriter{skip: skip}
	w.writeChildren(n, false)
	return w.sb.String()
}

// CleanTextLine is CleanTextContent on a single line, with single spaces.
func CleanTextLine(n Node, skip ...string) string {
	return strings.Join(strings.Fields(CleanTextContent(n, skip...)), " ")
}

// separator is white space between two pieces of text. A greater one replaces
// a smaller one next to it.
type separator int

const (
	noSeparator separator = iota
	spaceSeparator
	cellSeparator
	lineSeparator
)

type textWriter struct {
	sb      strings.Builder
	pending separator // written before the next text, so not at the end
	skip    []string
}

func (w *textWriter) writeChildren(n Node, preformatted bool) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch v := c.(type) {
		case *Text:
			if preformatted {
				w.write(v.Data)
			} else {
				w.writeCollapsed(v.Data)
			}
		case *Element:
			if !skipTextTags[v.LocalName()] && !slices.Contains(w.skip, v.LocalName()) && !isHiddenElement(v) {
				w.writeElement(v, preformatted)
			}
		}
	}
}

func (w *textWriter) writeElement(el *Element, preformatted bool) {
	name := el.LocalName()
	around := noSeparator
	switch {
	case blockTags[name]:
		around = lineSeparator
	case name == "td" || name == "th":
		around = cellSeparator
	case name == "select":
		around = spaceSeparator
	}

	w.separate(around)
	switch name {
	case "br":
		w.separate(lineSeparator)
	case "select":
		w.write(SelectSummary(el))
	case "pre", "textarea":
		w.writeChildren(el, true)
	default:
		w.writeChildren(el, preformatted)
	}
	w.separate(around)
}

func (w *textWriter) separate(s separator) {
	w.pending = max(w.pending, s)
}

// write writes s as it is, after the pending separator.
func (w *textWriter) write(s string) {
	if s == "" {
		return
	}
	if text := w.sb.String(); text != "" && !strings.HasSuffix(text, "\n") {
		w.sb.WriteString([]string{"", " ", "\t", "\n"}[w.pending])
	}
	w.pending = noSeparator
	w.sb.WriteString(s)
}

// writeCollapsed writes s with single spaces between words.
func (w *textWriter) writeCollapsed(s string) {
	for s != "" {
		end := strings.IndexFunc(s, isCollapsible)
		if end < 0 {
			end = len(s)
		}
		w.write(s[:end])
		rest := strings.TrimLeftFunc(s[end:], isCollapsible)
		if len(rest) < len(s)-end {
			w.separate(spaceSeparator)
		}
		s = rest
	}
}

// isCollapsible reports whether r is white space that only takes up room.
// Unlike browsers it includes the non-breaking space, which pages use for
// layout, but not the ideographic space, which is part of Japanese text.
func isCollapsible(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\f', '\u00a0':
		return true
	}
	return false
}

func isHiddenElement(el *Element) bool {
	if el.HasAttribute("hidden") {
		return true
	}
	if el.GetAttribute("aria-hidden") == "true" {
		return true
	}
	style := el.GetAttribute("style")
	if style != "" {
		lower := strings.ToLower(style)
		if strings.Contains(lower, "display:none") || strings.Contains(lower, "display: none") {
			return true
		}
	}
	return false
}
