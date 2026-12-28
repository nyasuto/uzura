package mcp_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

// TestSubprocess_Reload checks that the caller can tell old content from new,
// and can get the new one without losing the login or cart.
func TestSubprocess_Reload(t *testing.T) {
	var visits, sessions, orders atomic.Int32
	var down atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			panic(http.ErrAbortHandler)
		}
		if _, err := r.Cookie("cart"); err != nil {
			http.SetCookie(w, &http.Cookie{Name: "cart", Value: "1", Path: "/"})
			sessions.Add(1)
		}
		fmt.Fprintf(w, `<p>visit %d</p><h1>shop</h1><input name="q">
			<form method="post" action="/buy"><button id="go">buy</button></form>`, visits.Add(1))
	})
	mux.HandleFunc("POST /buy", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<p>order %d</p>`, orders.Add(1))
	})
	mux.HandleFunc("GET /buy", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<p>order list</p>`)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	cached := regexp.MustCompile(`^page_id: \w+\ncached: loaded \d+s ago$`)
	browse := func(path string, reload, wantCached bool, want string) {
		t.Helper()
		c := p.callTool(t, "browse", map[string]any{"url": ts.URL + path, "reload": reload}).Content
		if got := len(c) == 2 && cached.MatchString(c[0].Text); got != wantCached {
			t.Errorf("marked as cached: %v, want %v: %+v", got, wantCached, c)
		}
		if text := c[len(c)-1].Text; !strings.Contains(text, want) {
			t.Errorf("%q lacks %q", text, want)
		}
	}

	browse("/", true, false, "visit 1") // nothing to reload yet
	browse("/", false, true, "visit 1")
	browse("/", true, false, "visit 2")
	browse("/", false, true, "visit 2")
	if n := sessions.Load(); n != 1 {
		t.Errorf("%d carts were started, want 1: reloading lost the cookie", n)
	}

	// The node IDs of the old document must not act on the new one.
	node := map[string]any{"url": ts.URL + "/", "selector": "node:1", "action": "click"}
	p.callTool(t, "semantic_tree", map[string]any{"url": ts.URL + "/"})
	if r := p.callTool(t, "interact", node); r.IsError {
		t.Fatalf("node:1 before reloading: %s", r.Text())
	}
	browse("/", true, false, "visit 3")
	if r := p.callTool(t, "interact", node); !r.IsError || !strings.Contains(r.Text(), "run semantic_tree first") {
		t.Errorf("node:1 after reloading: %s", r.Text())
	}

	// A failed reload is an error, not old content, which stays available.
	down.Store(true)
	if r := p.callTool(t, "browse", map[string]any{"url": ts.URL + "/", "reload": true}); !r.IsError {
		t.Errorf("reload from a dead server: %s", r.Text())
	}
	browse("/", false, true, "visit 3")

	// Reloading the result of a form does not send the form again.
	p.callTool(t, "interact", map[string]any{"url": ts.URL + "/", "selector": "#go", "action": "click"})
	browse("/buy", false, true, "order 1")
	browse("/buy", true, false, "order list")
	if n := orders.Load(); n != 1 {
		t.Errorf("%d orders, want 1", n)
	}
}
