package uzura

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/markdown"
	"github.com/nyasuto/uzura/internal/page"
	"github.com/nyasuto/uzura/internal/semantic"
)

// Page is a page that has been loaded, like a tab of a browser. It moves on to
// other pages with [Page.Goto] and with what is done to its elements.
//
// A Page and its elements must not be used by several goroutines at a time.
// Different pages can, also those of the same [Browser]. A Page does not have to
// be closed.
type Page struct {
	page *page.Page
	// tree is what "node:12" refers to: the last SemanticTree, or nil. Everything
	// that may load another document goes through move, which drops it so that
	// the old document does not stay in memory.
	tree *semantic.Snapshot
}

// Goto loads url, which has to be absolute, in this Page. If that fails, the
// Page stays where it was.
func (p *Page) Goto(ctx context.Context, url string) error {
	_, err := p.move(func() (bool, error) { return true, p.page.Navigate(ctx, url) })
	return err
}

// move runs an action that may make the page load another document.
func (p *Page) move(action func() (navigated bool, err error)) (navigated bool, err error) {
	before := p.document()
	navigated, err = action()
	if p.document() != before {
		p.tree = nil
	}
	return navigated, publicError(err)
}

// document returns the current document. It is nil only until the first one is
// loaded, and callers do not get the Page before that.
func (p *Page) document() *dom.Document { return p.page.Document() }

// URL returns the URL of the page. After a redirect it is the one that the
// redirect led to.
func (p *Page) URL() string { return p.page.URL() }

// StatusCode returns the HTTP status code of the page.
func (p *Page) StatusCode() int { return p.page.ResponseStatusCode() }

// ContentType returns the Content-Type header of the page, such as
// "text/html; charset=utf-8", or "" if there was none.
func (p *Page) ContentType() string { return p.page.ResponseHeaders().Get("Content-Type") }

// Title returns the title of the page.
func (p *Page) Title() string { return strings.TrimSpace(p.document().Title()) }

// Text returns the title and the visible text of the page: a line per block or
// table row, with tabs between the cells of a row.
func (p *Page) Text() string { return dom.CleanTextContent(p.document()) }

// Markdown returns the main content of the page as Markdown, without menus and
// the like. Before it comes a block between "---" lines with the title, the URL
// and other metadata.
func (p *Page) Markdown() string { return markdown.RenderWithFallback(p.document(), p.URL()) }

// HTML returns the page as HTML, with the changes made since it was loaded.
func (p *Page) HTML() string { return dom.Serialize(p.document()) }

// SemanticTree returns the structure of the page as indented text: its regions,
// headings, texts, links and form controls. It goes down to maxDepth levels, or
// to 10 if maxDepth is 0.
//
// It is meant for language models. Links and controls have a number, as in
// "[link#12]", and [Page.Find] finds them as "node:12". The numbers are valid
// until the next call of SemanticTree or until the Page goes to another page.
//
// Lists, headings and tables show only their text. To get at links and controls
// in them, use a CSS selector, as in FindAll("li a").
func (p *Page) SemanticTree(maxDepth int) string {
	p.tree = semantic.NewSnapshot(p.document(), maxDepth)
	return p.tree.String()
}

// Find returns the first element that matches a CSS selector, or the one that
// [Page.SemanticTree] gave a number to, as "node:12". The error is
// [ErrNotFound] if there is none.
func (p *Page) Find(selector string) (*Element, error) {
	id, ok := semantic.ParseNodeSelector(selector)
	if !ok {
		return p.first(p.document(), selector)
	}
	el, err := p.tree.Element(id, p.document())
	switch {
	case errors.Is(err, semantic.ErrNodeGone):
		return nil, fmt.Errorf("%w: %s", ErrStale, selector)
	case err != nil:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, selector)
	}
	return &Element{page: p, el: el}, nil
}

// FindAll returns all elements that match a CSS selector, in the order of the
// page. It is not an error if there are none.
func (p *Page) FindAll(selector string) ([]*Element, error) {
	return p.all(p.document(), selector)
}

// queryable is what elements can be searched in: a document or an element.
type queryable interface {
	QuerySelector(selector string) (*dom.Element, error)
	QuerySelectorAll(selector string) ([]*dom.Element, error)
}

func (p *Page) first(in queryable, selector string) (*Element, error) {
	el, err := in.QuerySelector(selector)
	switch {
	case err != nil:
		return nil, err
	case el == nil:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, selector)
	}
	return &Element{page: p, el: el}, nil
}

func (p *Page) all(in queryable, selector string) ([]*Element, error) {
	found, err := in.QuerySelectorAll(selector)
	if err != nil {
		return nil, err
	}
	elements := make([]*Element, len(found))
	for i, el := range found {
		elements[i] = &Element{page: p, el: el}
	}
	return elements, nil
}
