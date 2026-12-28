package mcp

import (
	"context"
	"sync"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/page"
)

// pageKey identifies a cached page. A page opened with its scripts running is
// a different one from the static page at the same URL.
type pageKey struct {
	url string
	js  bool
}

// PageSession manages a cache of pages keyed by URL and by whether their
// scripts run. When the same page is requested multiple times, its DOM is reused.
type PageSession struct {
	mu       sync.Mutex
	pages    map[pageKey]*page.Page
	nodeMap  map[int]*dom.Element // semantic tree NodeID → DOM element
	nodePage *page.Page           // the page that nodeMap belongs to
}

// NewPageSession creates a new page session cache.
func NewPageSession() *PageSession {
	return &PageSession{
		pages:   make(map[pageKey]*page.Page),
		nodeMap: make(map[int]*dom.Element),
	}
}

// SetNodeMap stores the semantic tree NodeID → DOM element mapping of p.
func (ps *PageSession) SetNodeMap(p *page.Page, m map[int]*dom.Element) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.nodeMap = m
	ps.nodePage = p
}

// GetNodeByID returns the DOM element for a semantic tree NodeID of p, or nil
// if the last semantic tree was that of another page.
func (ps *PageSession) GetNodeByID(p *page.Page, id int) *dom.Element {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.nodePage != p {
		return nil
	}
	return ps.nodeMap[id]
}

// GetOrNavigate returns the cached page for key, or navigates to it and caches the result.
func (ps *PageSession) GetOrNavigate(ctx context.Context, key pageKey) (*page.Page, error) {
	ps.mu.Lock()
	if p, ok := ps.pages[key]; ok {
		ps.mu.Unlock()
		return p, nil
	}
	ps.mu.Unlock()

	// Cookies let a page keep its login or cart across the links and forms
	// used in it. Each page has its own jar.
	p := page.New(&page.Options{
		Fetcher:       network.NewFetcher(&network.FetcherOptions{EnableCookies: true}),
		EnableScripts: key.js,
	})
	if err := p.Navigate(ctx, key.url); err != nil {
		p.Close()
		return nil, err
	}

	ps.mu.Lock()
	// Check again in case another goroutine added the same page.
	if existing, ok := ps.pages[key]; ok {
		ps.mu.Unlock()
		p.Close()
		return existing, nil
	}
	ps.pages[key] = p
	ps.mu.Unlock()
	return p, nil
}

// Reload fetches key.url again, always with a GET, and keeps the cookies of the
// page cached for key. If the fetch fails, the cached page stays as it was.
func (ps *PageSession) Reload(ctx context.Context, key pageKey) (*page.Page, error) {
	p := ps.GetCached(key)
	if p == nil {
		return ps.GetOrNavigate(ctx, key)
	}
	doc := p.Document()
	err := p.Navigate(ctx, key.url)
	if p.Document() != doc {
		ps.forgetNodes(p)
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// forgetNodes drops the node IDs of p, whose document is gone.
func (ps *PageSession) forgetNodes(p *page.Page) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.nodePage == p {
		ps.nodeMap = make(map[int]*dom.Element)
		ps.nodePage = nil
	}
}

// GetCached returns the previously cached page for key, or nil if not cached.
func (ps *PageSession) GetCached(key pageKey) *page.Page {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.pages[key]
}

// Moved records that p, so far cached under old, has navigated. It is now
// found under its new URL, which matters for form results because they cannot
// be fetched again by URL. Asking for old loads it afresh.
func (ps *PageSession) Moved(old pageKey, p *page.Page) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	delete(ps.pages, old)
	moved := pageKey{url: p.URL(), js: old.js}
	if other, ok := ps.pages[moved]; ok && other != p {
		other.Close()
	}
	ps.pages[moved] = p
	// Node IDs may refer to the document that is gone.
	ps.nodeMap = make(map[int]*dom.Element)
	ps.nodePage = nil
}

// Close closes all cached pages and clears the cache.
func (ps *PageSession) Close() {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.pages {
		p.Close()
	}
	ps.pages = make(map[pageKey]*page.Page)
}
