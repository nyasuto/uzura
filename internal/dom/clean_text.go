package dom

import (
	"slices"
	"strings"
	"unicode/utf8"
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
	"nav": true, "ol": true, "optgroup": true, "option": true, "p": true, "pre": true, "search": true,
	"section": true, "summary": true, "table": true, "td": true,
	"th": true, "title": true, "tr": true, "ul": true,
}

// CleanTextContent returns the text of a node roughly as a browser shows it:
// one line per block or table row, tabs between the cells of a row, and no
// other white space than single spaces, except in <pre> and <textarea>. It
// leaves out script, style and hidden elements and those with one of the names
// in skip, and shortens each <select> to its chosen options (see SelectSummary).
func CleanTextContent(n Node, skip ...string) string {
	w := &textWriter{skip: skip}
	w.writeNode(n)
	return w.sb.String()
}

// ElementText returns the text of a single element that a caller picked, as
// CleanTextContent does for a page. Scripts stay as they are, because line
// breaks matter in them. If all of the text is hidden, as in an icon link, it
// is returned rather than none.
func ElementText(el *Element) string {
	switch el.LocalName() {
	case "script", "style":
		return el.TextContent()
	}
	if text := CleanTextContent(el); text != "" {
		return text
	}
	return CleanTextLine(el, LineOptions{Hidden: true})
}

// LineOptions change what CleanTextLine returns.
type LineOptions struct {
	Skip   []string // names of elements to leave out
	Hidden bool     // include hidden elements
	MaxLen int      // cut the text to this many bytes (see Truncate) if it is not 0
}

// CleanTextLine is like CleanTextContent, but returns a single line with single
// spaces. With a MaxLen it does not read more of a large element than it needs.
func CleanTextLine(n Node, opts LineOptions) string {
	w := &textWriter{skip: opts.Skip, hidden: opts.Hidden, maxLen: opts.MaxLen, singleLine: true}
	w.writeNode(n)
	text := strings.TrimSpace(w.sb.String())
	if opts.MaxLen > 0 {
		text = Truncate(text, opts.MaxLen)
	}
	return text
}

// Truncate cuts s to at most maxLen bytes, but not within a character, and
// marks the cut with an ellipsis.
func Truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	for maxLen > 0 && !utf8.RuneStart(s[maxLen]) {
		maxLen--
	}
	return s[:maxLen] + "…"
}

// separator is white space between two pieces of text. A greater one replaces
// a smaller one next to it.
type separator int

const (
	noSeparator separator = iota
	spaceSeparator
	lineSeparator
)

type textWriter struct {
	sb         strings.Builder
	pending    separator // written before the next text, so not at the end
	skip       []string
	hidden     bool // write hidden elements too
	singleLine bool
	maxLen     int // stop after this many bytes if it is not 0
}

// writeNode writes n, also if it is an element that would be left out as a
// part of another one. A Document stands for its root element, if it has one.
func (w *textWriter) writeNode(n Node) {
	if doc, ok := n.(*Document); ok {
		if root := doc.DocumentElement(); root != nil {
			w.writeElement(root, false)
		}
		return
	}
	preformatted := !w.singleLine && isPreformatted(n)
	if el, ok := n.(*Element); ok {
		w.writeElement(el, preformatted)
	} else {
		w.writeChildren(n, preformatted)
	}
}

// isPreformatted reports whether n is within a <pre>.
func isPreformatted(n Node) bool {
	for p := n.ParentNode(); p != nil; p = p.ParentNode() {
		if el, ok := p.(*Element); ok && el.LocalName() == "pre" {
			return true
		}
	}
	return false
}

func (w *textWriter) writeChildren(n Node, preformatted bool) {
	for c := n.FirstChild(); c != nil && !w.full(); c = c.NextSibling() {
		switch v := c.(type) {
		case *Text:
			if preformatted {
				w.write(v.Data)
			} else {
				w.writeCollapsed(v.Data)
			}
		case *Element:
			if !w.leavesOut(v) {
				w.writeElement(v, preformatted)
			}
		}
	}
}

func (w *textWriter) leavesOut(el *Element) bool {
	name := el.LocalName()
	if name == "select" && holdsMoreThanOptions(el) {
		return false // or the rest of the page may be lost
	}
	return skipTextTags[name] || slices.Contains(w.skip, name) || !w.hidden && isHiddenElement(el)
}

func (w *textWriter) writeElement(el *Element, preformatted bool) {
	name := el.LocalName()
	around := noSeparator
	switch {
	case blockTags[name]:
		around = lineSeparator
	case name == "select":
		around = spaceSeparator
	}

	w.separate(around)
	switch {
	case name == "br" && preformatted && !w.singleLine:
		w.write("\n")
	case name == "br":
		w.separate(lineSeparator)
	case name == "select":
		if summary, ok := SelectSummary(el); ok {
			w.write(summary)
		} else {
			w.writeChildren(el, preformatted)
		}
	case name == "tr" && !w.singleLine:
		w.writeRow(el)
	case name == "pre" || name == "textarea":
		w.writeChildren(el, !w.singleLine)
	default:
		w.writeChildren(el, preformatted)
	}
	w.separate(around)
}

// writeRow writes the cells of a table row with a tab between them, also around
// empty ones, so that each value stays in its column. Tables are also used for
// layout: a cell of several lines is written as a block of its own.
func (w *textWriter) writeRow(row *Element) {
	tabs := 0
	for c := row.FirstChild(); c != nil; c = c.NextSibling() {
		el, ok := c.(*Element)
		if !ok || w.leavesOut(el) {
			continue
		}
		if name := el.LocalName(); name != "td" && name != "th" {
			w.writeElement(el, false) // such as a <form>, which is no column
			continue
		}
		cell := &textWriter{skip: w.skip, hidden: w.hidden}
		cell.writeElement(el, false)
		text := strings.TrimRight(cell.sb.String(), "\n")
		switch {
		case strings.Contains(text, "\n"):
			w.separate(lineSeparator)
			w.write(text)
			w.separate(lineSeparator)
			tabs = 0
			continue
		case text != "":
			w.write(strings.Repeat("\t", tabs) + text)
			tabs = 0
		}
		tabs++
	}
}

func (w *textWriter) full() bool {
	return w.maxLen > 0 && w.sb.Len() > w.maxLen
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
		switch {
		case w.pending == noSeparator:
		case w.pending == lineSeparator && !w.singleLine:
			w.sb.WriteByte('\n')
		default:
			w.sb.WriteByte(' ')
		}
	}
	w.pending = noSeparator
	w.sb.WriteString(s)
}

// writeCollapsed writes s with single spaces between words.
func (w *textWriter) writeCollapsed(s string) {
	for s != "" && !w.full() {
		end := strings.IndexFunc(s, IsCollapsibleSpace)
		if end < 0 {
			end = len(s)
		}
		w.write(s[:end])
		rest := strings.TrimLeftFunc(s[end:], IsCollapsibleSpace)
		if len(rest) < len(s)-end {
			w.separate(spaceSeparator)
		}
		s = rest
	}
}

// IsCollapsibleSpace reports whether r is white space that only takes up room.
// Unlike browsers it includes the non-breaking space, which pages use for
// layout, but not the ideographic space, which is part of Japanese text.
func IsCollapsibleSpace(r rune) bool {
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
