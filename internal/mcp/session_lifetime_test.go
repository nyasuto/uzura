package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyasuto/uzura/internal/dom"
)

func newLifetimeSession(t *testing.T) (ps *PageSession, open func(path string) *heldPage) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<p>%s</p>`, r.URL.Path)
	}))
	t.Cleanup(ts.Close)
	ps = NewPageSession()
	t.Cleanup(ps.Close)
	return ps, func(path string) *heldPage {
		t.Helper()
		h, err := ps.Open(context.Background(), PageRef{URL: ts.URL + path})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
}

func TestPageSession_LimitClosesLeastRecentlyUsed(t *testing.T) {
	ps, open := newLifetimeSession(t)
	ps.maxPages = 2
	a, b := open("/a"), open("/b")
	if _, err := ps.Open(context.Background(), PageRef{PageID: a.id}); err != nil {
		t.Fatal(err)
	}
	c := open("/c")

	for _, tt := range []struct {
		h      *heldPage
		closed bool
	}{{a, false}, {b, true}, {c, false}} {
		_, err := ps.Open(context.Background(), PageRef{PageID: tt.h.id})
		if tt.h.page.IsClosed() != tt.closed || (err != nil) != tt.closed {
			t.Errorf("%s: closed=%v err=%v, want closed=%v", tt.h.key.url, tt.h.page.IsClosed(), err, tt.closed)
		}
		if tt.closed && (err == nil || !strings.Contains(err.Error(), "open it again with its url")) {
			t.Errorf("the error does not say how to go on: %v", err)
		}
	}
	if again := open("/b"); again == b || again.page.IsClosed() {
		t.Error("the URL of a closed page did not open a new one")
	}
}

// TestPageSession_FreesNodes checks that the elements of a semantic tree do not
// keep a document in memory that the page has left.
func TestPageSession_FreesNodes(t *testing.T) {
	ps, open := newLifetimeSession(t)
	h := open("/a")
	ps.SetNodeMap(h, map[int]*dom.Element{1: h.Document().DocumentElement()})
	if _, _, err := ps.Browse(context.Background(), PageRef{PageID: h.id}, true); err != nil {
		t.Fatal(err)
	}
	if h.nodes != nil {
		t.Error("the nodes of the old document are still held")
	}
}

func TestPageSession_ClosesIdlePages(t *testing.T) {
	ps, open := newLifetimeSession(t)
	ps.idleTimeout = time.Hour
	idle, used := open("/idle"), open("/used")

	ps.mu.Lock()
	idle.lastUsed = time.Now().Add(-ps.idleTimeout)
	ps.expiry.Reset(0)
	ps.mu.Unlock()

	select {
	case <-idle.page.Context().Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the idle page was not closed")
	}
	if used.page.IsClosed() {
		t.Error("the page in use was closed")
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.expiry == nil {
		t.Error("nothing will close the remaining page")
	}
}
