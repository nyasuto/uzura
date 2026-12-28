package mcp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyasuto/uzura/internal/css"
	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/html"
)

func parsePage(t *testing.T, body string) *dom.Document {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<body>" + body + "</body>"))
	if err != nil {
		t.Fatal(err)
	}
	doc.SetQueryEngine(css.NewEngine())
	return doc
}

func TestQueryHint(t *testing.T) {
	const releases = `<header><a href="/">Home</a></header><main>
		<section class="card"><h2 class="title">v2</h2><div class="box"><a class="link" href="/2">v2</a></div></section>
		<section class="card"><h2 class="title">v1</h2><div class="box"><a class="link" href="/1">v1</a></div></section></main><p id="2024">x</p>`
	const common = "the page has section.card (2), h2.title (2), a.link (2), a (1), div.box (2), header (1), main (1), p (1)"
	const link = " (such as `main > section.card > div.box > a.link`)"
	tests := []struct {
		name     string
		body     string
		selector string
		want     string
	}{
		{"example near the other parts", releases, "section h2 a", "matches of each part alone: `section` 2, `h2` 2, `a` 3" + link},
		{"child combinator", releases, "section>a", "matches of each part alone: `section` 2, `a` 3" + link},
		{"wrong ancestor", releases, "article .link", "matches of each part alone: `article` 0, `.link` 2" + link + "; " + common},
		{"wrong last part", releases, "section time", "matches of each part alone: `section` 2, `time` 0; " + common},
		{"escape", releases, `main #\32 024`, "matches of each part alone: `main` 1, `#\\32 024` 1 (such as `body > p`)"},
		{"html", releases, "html time", "matches of each part alone: `html` 1, `time` 0; " + common},
		{"single part", releases, ".release", common},
		{"list of selectors", releases, "time, table", common},
		{"many parts", releases, "a b c d e f g", common},
		{"part that is no selector", releases, "main > :nope", common},
		{"frequent kinds first", `<a class="x">1</a><li>2</li><li>3</li>`, "p", "the page has li (2), a.x (1)"},
		{"class that needs escaping", `<a class="md:flex w-1/2 card">x</a>`, "p", "the page has a.card (1)"},
		{"generated class", `<a class="` + strings.Repeat("x", 50) + `">x</a>`, "p", "the page has a (1)"},
		{"tag that reads like a message", "<ignore;`this> <a>x</a>", "p a", "matches of each part alone: `p` 0, `a` 1 (such as `body > * > a`); the page has a (1), * (1)"},
		{"elements without a class", `<div><p>x</p></div>`, "h1", "the page has div (1), p (1)"},
		{"empty page", ``, "main p", "matches of each part alone: `main` 0, `p` 0; the page is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := queryHint(parsePage(t, tt.body), tt.selector); got != tt.want {
				t.Errorf("queryHint(%q)\n got %s\nwant %s", tt.selector, got, tt.want)
			}
		})
	}
}

// A page must not be able to make the hint long: it has no max_length.
func TestQueryHint_IsShort(t *testing.T) {
	long := strings.Repeat("y", 35)
	var body strings.Builder
	for i := range 200 {
		body.WriteString("<" + strings.Repeat("x", i+1) + ` class="` + long + `">`)
	}
	body.WriteString("<" + strings.Repeat("z", 100_000) + "><a>")
	doc := parsePage(t, body.String())
	for _, selector := range []string{"table", "body table", "table a", "table ." + long, "table x"} {
		if hint := queryHint(doc, selector); len(hint) > 1000 {
			t.Errorf("%s: %d bytes: %.1000s", selector, len(hint), hint)
		}
	}
}

// To match several parts of a selector on this page takes longer than anyone
// waits, and the server answers one call at a time.
func TestSelectors_DeepPage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<main><div><div><div><div><button>ok</button></div></div></div></div></main>"+strings.Repeat("<div>", 400)+"<button>")
	}))
	defer ts.Close()
	session := NewPageSession()
	defer session.Close()
	h, err := session.Open(t.Context(), PageRef{URL: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	doc := h.Document()
	tests := map[string]func(){
		"hint":                        func() { queryHint(doc, "main div div div div time") },
		"hint, selector in a part":    func() { queryHint(doc, "div:not(main div div div div div) time") },
		"first element of the target": func() { _, _ = session.FindElement(h, "main div div div div button") },
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() { run(); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("no answer after 10 seconds")
			}
		})
	}
}
