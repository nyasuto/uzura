package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/page"
)

const (
	// maxPages limits the pages held at a time. Opening another one closes the
	// page that has not been used for the longest time.
	maxPages = 50
	// pageIdleTimeout is how long a page is held without being used.
	pageIdleTimeout = 30 * time.Minute
)

// pageKey identifies a page for callers that name it by URL. A page opened
// with its scripts running is a different one from the static page at the same URL.
type pageKey struct {
	url string
	js  bool
}

// heldPage is a page kept between tool calls. It has its own cookies, which
// stay with it wherever it navigates.
type heldPage struct {
	*page.Page
	id       string
	key      pageKey // the URL that the caller asked for, or that an action led to
	lastUsed time.Time
	nodes    map[int]*dom.Element // semantic tree NodeID → element of the current document
}

// shows reports whether the page is what a caller who asks for url gets. Its
// own URL is another one than its key if the server redirected.
func (h *heldPage) shows(url string) bool {
	return url == h.key.url || url == h.URL()
}

// PageSession holds the pages that tools work on. Callers name them by the ID
// that browse returned or by URL. What makes a page load another document has
// to go through Act, which keeps the session's records of the page right.
type PageSession struct {
	mu          sync.Mutex
	pages       map[string]*heldPage // by ID
	maxPages    int
	idleTimeout time.Duration
	expiry      *time.Timer // closes idle pages; nil while no page is held
}

// NewPageSession creates a session without pages.
func NewPageSession() *PageSession {
	return &PageSession{
		pages:       make(map[string]*heldPage),
		maxPages:    maxPages,
		idleTimeout: pageIdleTimeout,
	}
}

// SetNodeMap stores the semantic tree NodeID → DOM element mapping of h.
func (ps *PageSession) SetNodeMap(h *heldPage, m map[int]*dom.Element) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	h.nodes = m
}

// GetNodeByID returns the DOM element for a NodeID of the last semantic tree
// of h, or nil if there is none for its current document.
func (ps *PageSession) GetNodeByID(h *heldPage, id int) *dom.Element {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return h.nodes[id]
}

// Open returns the page that ref names. A URL that no held page is at is
// fetched into a new page.
func (ps *PageSession) Open(ctx context.Context, ref PageRef) (*heldPage, error) {
	if ref.PageID != "" && ref.URL != "" {
		return nil, errors.New("pass either page_id or url, not both (only browse takes both, to go to the url in that page)")
	}
	h, _, err := ps.Browse(ctx, ref, false)
	return h, err
}

// Browse is like Open, but ref may have both a page ID and a URL to go to in
// that page, and reload fetches a held page again, always with a GET. held
// reports whether the page was returned as it was. If a fetch fails, the page
// stays as it was.
func (ps *PageSession) Browse(ctx context.Context, ref PageRef, reload bool) (h *heldPage, held bool, err error) {
	h, err = ps.find(ref)
	if err != nil {
		return nil, false, err
	}
	if h == nil {
		h, err = ps.openNew(ctx, pageKey{url: ref.URL, js: ref.JS})
		return h, false, err
	}
	url := ref.URL
	if url == "" {
		url = h.URL()
	}
	if !reload && h.shows(url) {
		return h, true, nil
	}
	if err := ps.navigate(ctx, h, url); err != nil {
		return nil, false, err
	}
	return h, false, nil
}

// find returns the held page that ref names and marks it as used. It returns
// nil without an error for a URL that has to be fetched.
func (ps *PageSession) find(ref PageRef) (*heldPage, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	var h *heldPage
	if ref.PageID == "" {
		h = ps.lastLoaded(pageKey{url: ref.URL, js: ref.JS})
	} else {
		h = ps.pages[ref.PageID]
		if h == nil {
			return nil, ps.unknownPage(ref.PageID)
		}
		if ref.JS && !h.key.js {
			return nil, fmt.Errorf("page %s was opened without js; pass its url with js: true instead of page_id to open it with scripts", ref.PageID)
		}
	}
	if h != nil {
		h.lastUsed = time.Now()
	}
	return h, nil
}

// lastLoaded returns the page at key, or nil. If there are several, it is the
// one that got there last. ps.mu must be held.
func (ps *PageSession) lastLoaded(key pageKey) *heldPage {
	var last *heldPage
	for _, h := range ps.pages {
		if h.key == key && (last == nil || h.LoadedAt().After(last.LoadedAt())) {
			last = h
		}
	}
	return last
}

func (ps *PageSession) unknownPage(id string) error {
	return fmt.Errorf("no page %s: pages close after %d minutes without use, when more than %d are open and when the server restarts; open it again with its url",
		id, int(ps.idleTimeout.Minutes()), ps.maxPages)
}

// openNew fetches key.url into a new page.
func (ps *PageSession) openNew(ctx context.Context, key pageKey) (*heldPage, error) {
	// Cookies let a page keep its login or cart across the links and forms
	// used in it. Each page has its own jar.
	p := page.New(&page.Options{
		Fetcher:       network.NewFetcher(&network.FetcherOptions{EnableCookies: true}),
		EnableScripts: key.js,
	})
	if err := p.Navigate(ctx, key.url); err != nil {
		_ = p.Close()
		return nil, err
	}

	ps.mu.Lock()
	defer ps.mu.Unlock()
	for len(ps.pages) >= ps.maxPages {
		ps.drop(ps.leastRecentlyUsed())
	}
	// The ID is random, so that one from before a restart of the server cannot
	// name a page of this one.
	h := &heldPage{Page: p, id: "p_" + strings.ToLower(rand.Text()[:8]), key: key, lastUsed: time.Now()}
	ps.pages[h.id] = h
	if ps.expiry == nil {
		ps.expiry = time.AfterFunc(ps.idleTimeout, ps.closeIdle)
	}
	return h, nil
}

// navigate loads url in h, which keeps its cookies.
func (ps *PageSession) navigate(ctx context.Context, h *heldPage, url string) error {
	key := h.key.url
	if !h.shows(url) {
		key = url
	}
	err := ps.Act(h, func() error { return h.Navigate(ctx, url) })
	if err == nil {
		// Callers go on with the URL they asked for, also after a redirect.
		ps.mu.Lock()
		h.key.url = key
		ps.mu.Unlock()
	}
	return err
}

// Act runs an action that may make h load another document. By URL the page is
// then found under its new one, which matters for form results because they
// cannot be fetched again. Asking for the old URL loads it afresh.
func (ps *PageSession) Act(h *heldPage, action func() error) error {
	doc := h.Document()
	err := action()
	if h.Document() != doc { // also possible with an error, if scripts went on from there
		ps.mu.Lock()
		h.key.url = h.URL()
		h.nodes = nil
		ps.mu.Unlock()
	}
	return err
}

// ClosePage closes the page with the given ID and forgets its cookies.
func (ps *PageSession) ClosePage(id string) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	h := ps.pages[id]
	if h == nil {
		return ps.unknownPage(id)
	}
	ps.drop(h)
	return nil
}

// closeIdle closes the pages that have not been used for idleTimeout, and
// comes back when the next one may be due.
func (ps *PageSession) closeIdle() {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, h := range ps.pages {
		if time.Since(h.lastUsed) >= ps.idleTimeout {
			ps.drop(h)
		}
	}
	ps.expiry = nil
	if h := ps.leastRecentlyUsed(); h != nil {
		ps.expiry = time.AfterFunc(ps.idleTimeout-time.Since(h.lastUsed), ps.closeIdle)
	}
}

// leastRecentlyUsed returns nil if no page is held. ps.mu must be held.
func (ps *PageSession) leastRecentlyUsed() *heldPage {
	var oldest *heldPage
	for _, h := range ps.pages {
		if oldest == nil || h.lastUsed.Before(oldest.lastUsed) {
			oldest = h
		}
	}
	return oldest
}

// drop closes h and forgets it. ps.mu must be held.
func (ps *PageSession) drop(h *heldPage) {
	delete(ps.pages, h.id)
	_ = h.Close()
}

// Close closes all held pages.
func (ps *PageSession) Close() {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, h := range ps.pages {
		ps.drop(h)
	}
	if ps.expiry != nil {
		ps.expiry.Stop()
		ps.expiry = nil
	}
}
