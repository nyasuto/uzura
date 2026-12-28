package mcp

import (
	"context"
	"sync"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/page"
)

// PageSession manages a cache of pages keyed by URL.
// When the same URL is requested multiple times, the existing page's DOM is reused.
type PageSession struct {
	mu      sync.Mutex
	pages   map[string]*page.Page
	nodeMap map[int]*dom.Element // semantic tree NodeID → DOM element
}

// NewPageSession creates a new page session cache.
func NewPageSession() *PageSession {
	return &PageSession{
		pages:   make(map[string]*page.Page),
		nodeMap: make(map[int]*dom.Element),
	}
}

// SetNodeMap stores a semantic tree NodeID → DOM element mapping.
func (ps *PageSession) SetNodeMap(m map[int]*dom.Element) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.nodeMap = m
}

// GetNodeByID returns the DOM element for a semantic tree NodeID.
func (ps *PageSession) GetNodeByID(id int) *dom.Element {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.nodeMap[id]
}

// GetOrNavigate returns a cached page for the URL, or navigates to it and caches the result.
func (ps *PageSession) GetOrNavigate(ctx context.Context, url string) (*page.Page, error) {
	ps.mu.Lock()
	if p, ok := ps.pages[url]; ok {
		ps.mu.Unlock()
		return p, nil
	}
	ps.mu.Unlock()

	// Cookies let a page keep its login or cart across the links and forms
	// used in it. Each page has its own jar.
	p := page.New(&page.Options{
		Fetcher: network.NewFetcher(&network.FetcherOptions{EnableCookies: true}),
	})
	if err := p.Navigate(ctx, url); err != nil {
		p.Close()
		return nil, err
	}

	ps.mu.Lock()
	// Check again in case another goroutine added the same URL.
	if existing, ok := ps.pages[url]; ok {
		ps.mu.Unlock()
		p.Close()
		return existing, nil
	}
	ps.pages[url] = p
	ps.mu.Unlock()
	return p, nil
}

// GetCached returns a previously cached page for the URL, or nil if not cached.
func (ps *PageSession) GetCached(url string) *page.Page {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.pages[url]
}

// Moved records that p, so far cached under oldURL, has navigated. It is now
// found under its new URL, which matters for form results because they cannot
// be fetched again by URL. Asking for oldURL loads it afresh.
func (ps *PageSession) Moved(oldURL string, p *page.Page) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	delete(ps.pages, oldURL)
	newURL := p.URL()
	if other, ok := ps.pages[newURL]; ok && other != p {
		other.Close()
	}
	ps.pages[newURL] = p
	// Node IDs may refer to the document that is gone.
	ps.nodeMap = make(map[int]*dom.Element)
}

// Close closes all cached pages and clears the cache.
func (ps *PageSession) Close() {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, p := range ps.pages {
		p.Close()
	}
	ps.pages = make(map[string]*page.Page)
}
