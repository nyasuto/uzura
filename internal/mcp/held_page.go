package mcp

import (
	"net/http"
	"time"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/page"
	"github.com/nyasuto/uzura/internal/semantic"
)

// pageKey identifies a page for callers that name it by URL. A page opened
// with its scripts running is a different one from the static page at the same URL.
type pageKey struct {
	url string
	js  bool
}

// heldPage is a page kept between tool calls. It has its own cookies, which
// stay with it wherever it navigates.
//
// Tools can read the page through the methods below. Everything that may
// change it goes through PageSession.Act, because the session has to know when
// the page shows another document.
type heldPage struct {
	page     *page.Page // use PageSession.Act instead, see above
	id       string     // the page_id of the tools
	key      pageKey    // the URL that the caller asked for, or that an action led to
	lastUsed time.Time
	tree     *semantic.Snapshot // the last one of the current document, or nil
}

// Document returns the current document, or nil if the page was closed.
func (h *heldPage) Document() *dom.Document { return h.page.Document() }

// URL returns the URL of the current document.
func (h *heldPage) URL() string { return h.page.URL() }

// ResponseStatusCode returns the HTTP status code of the current document.
func (h *heldPage) ResponseStatusCode() int { return h.page.ResponseStatusCode() }

// ResponseHeaders returns the HTTP headers of the current document.
func (h *heldPage) ResponseHeaders() http.Header { return h.page.ResponseHeaders() }

// StrandedBy returns where the scripts of the page wanted to go in vain, or nil.
func (h *heldPage) StrandedBy() *page.StrandedError { return h.page.StrandedBy() }

// LoadedAt returns when the current document was loaded.
func (h *heldPage) LoadedAt() time.Time { return h.page.LoadedAt() }

// shows reports whether the page is what a caller who asks for url gets. Its
// own URL is another one than its key if the server redirected.
func (h *heldPage) shows(url string) bool {
	return url == h.key.url || url == h.URL()
}
