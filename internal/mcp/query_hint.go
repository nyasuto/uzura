package mcp

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

const (
	// maxHintTags limits how many kinds of elements a hint lists.
	maxHintTags = 8
	// maxHintPath limits how many ancestors a hint shows of an element.
	maxHintPath = 4
	// maxHintName leaves out generated class names, which are long and of no use.
	maxHintName = 40
)

// queryHint says what the page has instead, for a selector that matches
// nothing. It takes a few hundred bytes, less than the guess it saves.
func queryHint(doc *dom.Document, selector string) string {
	count := func(sel string) (int, *dom.Element) {
		found, err := doc.QuerySelectorAll(sel)
		if err != nil || len(found) == 0 {
			return 0, nil
		}
		return len(found), found[0]
	}

	var hints []string
	parts := splitSelector(selector)
	failing := 0 // the first part with which the selector matches nothing
	for i := len(parts) - 1; i > 0; i-- {
		prefix := selector[:parts[i-1].end]
		if n, _ := count(prefix); n > 0 {
			hints = append(hints, fmt.Sprintf("%#q matches %d", prefix, n))
			failing = i
			break
		}
	}
	if len(parts) > 1 {
		part := selector[parts[failing].start:parts[failing].end]
		if n, first := count(part); n > 0 {
			return strings.Join(append(hints, fmt.Sprintf("%#q matches %d, the first at %#q", part, n, elementPath(first))), "; ")
		}
		hints = append(hints, fmt.Sprintf("%#q matches 0", part))
	}
	if common := commonElements(doc); common != "" {
		hints = append(hints, "the page has "+common)
	}
	return strings.Join(hints, "; ")
}

// selectorPart is the range of a compound selector, such as `li.item`, within a
// longer one.
type selectorPart struct{ start, end int }

// splitSelector finds the compound selectors that combinators join. It returns
// nil for a list of selectors: none of them is closer to a match than another.
func splitSelector(selector string) []selectorPart {
	var parts []selectorPart
	start := -1 // of the current part
	depth := 0  // of brackets
	var quote byte
	for i := 0; i < len(selector); i++ {
		c := selector[i]
		switch {
		case c == '\\':
			if start < 0 {
				start = i
			}
			i++
			continue
		case quote != 0:
			if c == quote {
				quote = 0
			}
			continue
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth > 0:
			continue
		case c == ',':
			return nil
		case strings.IndexByte(" \t\n\r\f>+~", c) >= 0:
			if start >= 0 {
				parts = append(parts, selectorPart{start, i})
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		parts = append(parts, selectorPart{start, len(selector)})
	}
	return parts
}

// elementPath returns a selector for el and its nearest ancestors.
func elementPath(el *dom.Element) string {
	var path []string
	for n := dom.Node(el); n != nil && len(path) < maxHintPath; n = n.ParentNode() {
		if e, ok := n.(*dom.Element); ok && e.LocalName() != "html" {
			path = append(path, elementKind(e))
		}
	}
	slices.Reverse(path)
	return strings.Join(path, " > ")
}

// plainClass matches class names that need no escaping in a selector.
var plainClass = regexp.MustCompile(`^[A-Za-z_][\w-]*$`)

// elementKind returns the tag of el with its first class.
func elementKind(el *dom.Element) string {
	for _, class := range strings.Fields(el.ClassName()) {
		if len(class) <= maxHintName && plainClass.MatchString(class) {
			return el.LocalName() + "." + class
		}
	}
	return el.LocalName()
}

// contentTags are the elements that queries usually look for. The others say
// little about a page unless they have a class.
var contentTags = []string{
	"h1", "h2", "h3", "h4", "h5", "h6", "a", "li", "tr", "article", "section",
	"time", "input", "select", "button",
}

// commonElements lists the most frequent kinds of elements, those with content
// first.
func commonElements(doc *dom.Document) string {
	elements, err := doc.QuerySelectorAll("body *")
	if err != nil {
		return ""
	}
	counts := make(map[string]int)
	var content, others []string // kinds in document order
	for _, el := range elements {
		kind := elementKind(el)
		if len(kind) > 2*maxHintName {
			continue
		}
		counts[kind]++
		if counts[kind] > 1 {
			continue
		}
		if slices.Contains(contentTags, el.LocalName()) {
			content = append(content, kind)
		} else if strings.Contains(kind, ".") {
			others = append(others, kind)
		}
	}
	byCount := func(a, b string) int { return counts[b] - counts[a] }
	slices.SortStableFunc(content, byCount)
	slices.SortStableFunc(others, byCount)
	kinds := slices.Concat(content, others)
	kinds = kinds[:min(len(kinds), maxHintTags)]
	for i, kind := range kinds {
		kinds[i] = fmt.Sprintf("%s (%d)", kind, counts[kind])
	}
	return strings.Join(kinds, ", ")
}
