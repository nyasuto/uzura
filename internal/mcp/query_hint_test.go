package mcp

import (
	"strings"
	"testing"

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
	const releases = `<main><section class="card"><h2 class="title">v2</h2><div class="box"><a class="link" href="/2">v2</a></div></section>
		<section class="card"><h2 class="title">v1</h2><div class="box"><a class="link" href="/1">v1</a></div></section></main>`
	const common = "the page has section.card (2), h2.title (2), a.link (2), div.box (2)"
	tests := []struct {
		name     string
		body     string
		selector string
		want     string
	}{
		{"right element, wrong place", releases, "section h2 a",
			"`section h2` matches 2; `a` matches 2, the first at `main > section.card > div.box > a.link`"},
		{"child combinator", releases, "section>a", "`section` matches 2; `a` matches 2, the first at `main > section.card > div.box > a.link`"},
		{"wrong ancestor", releases, "article .link", "`article` matches 0; " + common},
		{"wrong last part", releases, "section time", "`section` matches 2; `time` matches 0; " + common},
		{"html is an element too", releases, "html time", "`html` matches 1; `time` matches 0; " + common},
		{"single part", releases, ".release", common},
		{"spaces in brackets and quotes", releases, `section a[title="a b, c"]`, "`section` matches 2; `a[title=\"a b, c\"]` matches 0; " + common},
		{"list of selectors", releases, "time, table", common},
		{"class that needs escaping", `<a class="md:flex w-1/2 card">x</a>`, "p", "the page has a.card (1)"},
		{"generated class", `<a class="` + strings.Repeat("x", 50) + `">x</a>`, "p", "the page has a (1)"},
		{"elements without a class", `<div><span>x</span></div>`, "p", ""},
		{"empty page", ``, "main p", "`main` matches 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := queryHint(parsePage(t, tt.body), tt.selector); got != tt.want {
				t.Errorf("queryHint(%q)\n got %s\nwant %s", tt.selector, got, tt.want)
			}
		})
	}
}

// A page must not be able to make the hint, which comes with little context
// and has no max_length, long.
func TestQueryHint_IsShort(t *testing.T) {
	var body strings.Builder
	for i := range 200 {
		body.WriteString("<" + strings.Repeat("x", i+1) + ` class="` + strings.Repeat("y", 35) + `"></a>`)
	}
	doc := parsePage(t, body.String())
	for _, selector := range []string{"table", "body table", "table ." + strings.Repeat("y", 35)} {
		if hint := queryHint(doc, selector); len(hint) > 1000 {
			t.Errorf("%s: %d bytes: %s", selector, len(hint), hint)
		}
	}
}
