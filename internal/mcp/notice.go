package mcp

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/markdown"
	"github.com/nyasuto/uzura/internal/network"
)

// maxPlaceholderLength is the length in runes up to which the text of a page
// that asks for JavaScript is taken for a placeholder. It has to be short: many
// sites ask on every page, also on one that only says that they are closed.
const maxPlaceholderLength = 50

// contentResult returns text as the result of a tool. A notice goes before it
// as an item of its own, so that it cannot be mistaken for page content.
func contentResult(notice, text string) *ToolCallResult {
	content := []ToolContent{{Type: "text", Text: text}}
	if notice != "" {
		content = []ToolContent{{Type: "text", Text: notice}, content[0]}
	}
	return &ToolCallResult{Content: content}
}

// openNotice tells the caller why the page they named as ref may not be what
// they expect. It is empty, and so costs no tokens, for an ordinary page.
func openNotice(ref PageRef, p *heldPage) string {
	var lines []string
	if status := p.ResponseStatusCode(); status != http.StatusOK {
		lines = append(lines, fmt.Sprintf("status: %d", status))
	}
	if u := p.URL(); ref.URL != "" && u != ref.URL {
		lines = append(lines, "redirected: "+shorten(u))
	}
	return strings.Join(append(lines, documentNotices(p)...), "\n")
}

// documentNotices says what is unusual about the current document of p,
// however the caller got there. The kinds of notices are also listed in
// noticeDescription and in the README.
func documentNotices(p *heldPage) []string {
	return append(strandedNotice(p), unreadableReasons(p)...)
}

// strandedNotice tells where the scripts of the page wanted to go in vain.
func strandedNotice(p *heldPage) []string {
	err := p.StrandedBy()
	if err == nil {
		return nil
	}
	return []string{fmt.Sprintf("not followed: the page's scripts tried to go on to %s: %s", shorten(err.URL), shorten(err.Reason()))}
}

// shorten limits what a page can put into a notice, which comes with every
// result and does not count towards max_length. The URL after "navigated" stays
// whole, because callers may need it to go on.
func shorten(s string) string {
	const limit = 200
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + "..."
}

// unreadableReasons says what keeps the content of the page from being read.
func unreadableReasons(p *heldPage) []string {
	doc := p.Document()
	if doc == nil {
		return nil
	}
	vendor := network.DetectBotCheck(p.ResponseHeaders(), p.ResponseStatusCode(), func() string {
		return dom.Serialize(doc)
	})
	if vendor != "" {
		// Such pages also ask for JavaScript, but running it does not help.
		return []string{fmt.Sprintf("blocked: bot protection (%s) answered instead of the page", vendor)}
	}

	runnable, module := js.HasPageCode(doc), hasModuleScript(doc)
	switch {
	case !runnable && !module:
	case !p.key.js && runnable && (isPlaceholder(doc) || asksForScripts(doc)):
		return []string{"needs js: little content without the page's scripts, try js: true"}
	case (p.key.js || !runnable) && isPlaceholder(doc):
		return []string{"needs js: no content, the page's scripts may need features Uzura lacks (ES modules, fetch)"}
	}
	return nil
}

// isPlaceholder reports whether the page shows nothing, or only that it is
// loading. A page with links or form controls has something to offer even if
// it has no text.
func isPlaceholder(doc *dom.Document) bool {
	if !markdown.DetectSPA(doc) {
		return false
	}
	// This also goes for a page that says "Loading...": a stylesheet, which is
	// not read here, often hides that until a script needs it.
	el, err := doc.DocumentElement().QuerySelector(`a[href], button, select, textarea, input:not([type="hidden"])`)
	return err == nil && el == nil
}

// asksForScripts reports whether a page with little text says in a <noscript>
// that it needs JavaScript, like an app that only comes with its header.
func asksForScripts(doc *dom.Document) bool {
	if utf8.RuneCountInString(visibleText(doc)) > maxPlaceholderLength {
		return false
	}
	for _, text := range markdown.ExtractNoscriptContent(doc) {
		if strings.Contains(strings.ToLower(text), "javascript") {
			return true
		}
	}
	return false
}

// visibleText returns the text of the page with single spaces.
func visibleText(doc *dom.Document) string {
	body := doc.Body()
	if body == nil {
		return ""
	}
	return strings.Join(strings.Fields(dom.CleanTextContent(body)), " ")
}

func hasModuleScript(doc *dom.Document) bool {
	for _, s := range doc.GetElementsByTagName("script") {
		if strings.EqualFold(strings.TrimSpace(s.GetAttribute("type")), "module") {
			return true
		}
	}
	return false
}
