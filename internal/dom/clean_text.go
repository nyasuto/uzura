package dom

import (
	"slices"
	"strings"
)

// skipTextTags are elements whose text content should be excluded
// from clean text extraction (script, style, noscript, template).
var skipTextTags = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
	"template": true,
}

// CleanTextContent extracts visible text content from a node,
// skipping script, style, noscript, template, and hidden elements.
// Elements with one of the names in skip are left out as well.
// Unlike TextContent(), this is optimized for AI-readable output.
func CleanTextContent(n Node, skip ...string) string {
	var sb strings.Builder
	collectCleanText(&sb, n, skip)
	return sb.String()
}

func collectCleanText(sb *strings.Builder, n Node, skip []string) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch v := c.(type) {
		case *Text:
			sb.WriteString(v.Data)
		case *Element:
			if skipTextTags[v.LocalName()] || slices.Contains(skip, v.LocalName()) || isHiddenElement(v) {
				continue
			}
			collectCleanText(sb, v, skip)
		}
	}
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
