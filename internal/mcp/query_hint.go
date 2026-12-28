package mcp

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/nyasuto/uzura/internal/css"
	"github.com/nyasuto/uzura/internal/dom"
)

const (
	// maxHintParts limits how many parts of a selector a hint explains.
	maxHintParts = 6
	// maxHintKinds limits how many kinds of elements a hint lists.
	maxHintKinds = 8
	// maxHintPath limits how many elements the path to an example has.
	maxHintPath = 4
	// maxHintName leaves out generated names, which are long and of no use.
	maxHintName = 40
)

// queryHint says what the page has instead, for a selector that matches
// nothing. It takes a few hundred bytes, less than the guess it saves.
//
// It looks up the parts of the selector one by one. Matching several of them
// together can take forever if one is missing, because the selector engine then
// tries all combinations of ancestors. The same goes for a part that has such a
// selector in parentheses, as in :not(main div).
func queryHint(doc *dom.Document, selector string) string {
	parts := css.Compounds(selector)
	if len(parts) < 2 || len(parts) > maxHintParts || slices.ContainsFunc(parts, isNested) {
		return commonElements(doc)
	}
	var counts []string
	missing := false
	matched := make(map[*dom.Element]bool) // by any part but the last
	var last []*dom.Element
	for i, part := range parts {
		found, err := doc.QuerySelectorAll(part)
		if err != nil {
			return commonElements(doc)
		}
		counts = append(counts, fmt.Sprintf("%#q %d", part, len(found)))
		missing = missing || len(found) == 0
		if i == len(parts)-1 {
			last = found
			break
		}
		for _, el := range found {
			matched[el] = true
		}
	}
	hint := "matches of each part alone: " + strings.Join(counts, ", ")
	if len(last) > 0 {
		hint += fmt.Sprintf(" (such as %#q)", elementPath(closest(last, matched)))
	}
	if missing {
		hint += "; " + commonElements(doc)
	}
	return hint
}

// isNested reports whether a compound selector has a combinator in parentheses.
func isNested(part string) bool {
	_, inner, found := strings.Cut(part, "(")
	return found && strings.ContainsAny(inner, " \t\n\r\f>+~")
}

// closest returns the element with the most ancestors in matched: the one that
// the caller is most likely to look for. It looks at the first ones only.
func closest(elements []*dom.Element, matched map[*dom.Element]bool) *dom.Element {
	best, bestCount := elements[0], -1
	for _, el := range elements[:min(len(elements), 1000)] {
		count := 0
		for n := el.ParentNode(); n != nil; n = n.ParentNode() {
			if parent, ok := n.(*dom.Element); ok && matched[parent] {
				count++
			}
		}
		if count > bestCount {
			best, bestCount = el, count
		}
	}
	return best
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

// plainName matches names that need no escaping in a selector. Tag names can
// have almost any character, and so could pass a message from the page off as
// one from Uzura.
var plainName = regexp.MustCompile(`^[A-Za-z_][\w-]*$`)

func isPlainName(name string) bool {
	return len(name) <= maxHintName && plainName.MatchString(name)
}

// elementKind returns the tag of el with its first class that is a plain name,
// or "*" if the tag is not one.
func elementKind(el *dom.Element) string {
	kind := el.LocalName()
	if !isPlainName(kind) {
		return "*"
	}
	for _, class := range strings.Fields(el.ClassName()) {
		if isPlainName(class) {
			return kind + "." + class
		}
	}
	return kind
}

// contentTags are the elements that queries usually look for. The others say
// little about a page unless they have a class.
var contentTags = []string{
	"h1", "h2", "h3", "h4", "h5", "h6", "a", "li", "tr", "article", "section",
	"time", "input", "select", "button",
}

// commonElements lists the most frequent kinds of elements, those that queries
// usually look for first.
func commonElements(doc *dom.Document) string {
	elements, err := doc.QuerySelectorAll("body *")
	if err != nil || len(elements) == 0 {
		return "the page is empty"
	}
	counts := make(map[string]int)
	var content, classed, plain []string // kinds in document order
	for _, el := range elements {
		kind := elementKind(el)
		counts[kind]++
		switch {
		case counts[kind] > 1:
		case slices.Contains(contentTags, el.LocalName()):
			content = append(content, kind)
		case strings.Contains(kind, "."):
			classed = append(classed, kind)
		default:
			plain = append(plain, kind)
		}
	}
	var kinds []string
	for _, group := range [][]string{content, classed, plain} {
		slices.SortStableFunc(group, func(a, b string) int { return counts[b] - counts[a] })
		kinds = append(kinds, group...)
	}
	kinds = kinds[:min(len(kinds), maxHintKinds)]
	for i, kind := range kinds {
		kinds[i] = fmt.Sprintf("%s (%d)", kind, counts[kind])
	}
	return "the page has " + strings.Join(kinds, ", ")
}
