package mcp_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// requestLog records the requests that reach a test server.
type requestLog struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (l *requestLog) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead && r.URL.Path != "/favicon.ico" { // not a resource hint
			l.mu.Lock()
			l.requests = append(l.requests, r)
			l.mu.Unlock()
		}
		h.ServeHTTP(w, r)
	})
}

// take returns the requests since the last call.
func (l *requestLog) take() []*http.Request {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer func() { l.requests = nil }()
	return l.requests
}

// TestSubprocess_PageIDReload checks which URL a reload fetches. Fetching the
// one that redirected would repeat what it does, such as adding to a cart.
func TestSubprocess_PageIDReload(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /add", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cart", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /cart", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<p>cart</p>`) })
	var log requestLog
	ts := httptest.NewServer(log.wrap(mux))
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	id := p.openPage(t, map[string]any{"url": ts.URL + "/add"})
	log.take()

	for _, tt := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"held", map[string]any{"page_id": id}, nil},
		{"held under the URL it is at", map[string]any{"page_id": id, "url": ts.URL + "/cart"}, nil},
		{"held under the URL asked for", map[string]any{"page_id": id, "url": ts.URL + "/add"}, nil},
		{"where the page is", map[string]any{"page_id": id, "reload": true}, []string{"/cart"}},
		{"the given URL", map[string]any{"page_id": id, "url": ts.URL + "/cart", "reload": true}, []string{"/cart"}},
		{"still found by the URL asked for", map[string]any{"url": ts.URL + "/add"}, nil},
		{"the redirecting URL if it is given", map[string]any{"url": ts.URL + "/add", "reload": true}, []string{"/add", "/cart"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if r := p.callTool(t, "browse", tt.args); r.IsError || !strings.Contains(r.Text(), "cart") {
				t.Errorf("result: %+v", r)
			}
			var got []string
			for _, r := range log.take() {
				got = append(got, r.URL.Path)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("fetched %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSubprocess_PageIDKeepsURLPrivate checks that going to a URL does not
// tell the server where the page was before.
func TestSubprocess_PageIDKeepsURLPrivate(t *testing.T) {
	var log requestLog
	page := log.wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<p>page</p>`) }))
	from, to := httptest.NewServer(page), httptest.NewServer(page)
	defer from.Close()
	defer to.Close()

	p := startMCP(t)
	p.initialize(t)
	id := p.openPage(t, map[string]any{"url": strings.Replace(from.URL, "://", "://user:pass@", 1) + "/reset?token=secret"})
	log.take()
	p.callTool(t, "browse", map[string]any{"page_id": id, "url": to.URL + "/other"})
	got := log.take()
	if len(got) != 1 {
		t.Fatalf("%d requests, want 1", len(got))
	}
	if referer := got[0].Header.Get("Referer"); referer != "" {
		t.Errorf("Referer = %q, want none", referer)
	}
}

// TestSubprocess_PagesAtSameURL checks which page a URL stands for when
// several are at it: the last one to get there, among those still there.
func TestSubprocess_PagesAtSameURL(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /form", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<form method="post" action="/done"><input name="memo"><button>save</button></form>`)
	})
	mux.HandleFunc("GET /start", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<a href="/form">form</a>`) })
	mux.HandleFunc("GET /next", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("POST /done", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `<p>saved %s</p>`, r.FormValue("memo")) })
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	atForm := map[string]any{"url": ts.URL + "/form"}
	fill := func(ref map[string]any, value string) {
		t.Helper()
		args := map[string]any{"selector": "input", "action": "fill", "value": value}
		for k, v := range ref {
			args[k] = v
		}
		if r := p.callTool(t, "interact", args); r.IsError {
			t.Fatal(r.Text())
		}
	}
	wantValue := func(when, want string) {
		t.Helper()
		r := p.callTool(t, "evaluate", map[string]any{"url": ts.URL + "/form", "script": `document.querySelector("input").value`})
		if r.Text() != want {
			t.Errorf("%s: the page at the URL has %q, want %q", when, r.Text(), want)
		}
	}

	first := p.openPage(t, atForm)
	fill(atForm, "first")
	arrive := func(value string) map[string]any {
		t.Helper()
		page := map[string]any{"page_id": p.openPage(t, map[string]any{"url": ts.URL + "/start"})}
		p.callTool(t, "interact", map[string]any{"page_id": page["page_id"], "selector": "a", "action": "click"})
		fill(page, value)
		return page
	}
	second := arrive("second")
	wantValue("a second page arrived", "second")
	p.callTool(t, "browse", map[string]any{"page_id": second["page_id"], "url": ts.URL + "/next"})
	wantValue("it left", "first")
	third := arrive("third")
	fill(map[string]any{"page_id": first}, "first") // using a page does not make it the last to arrive
	wantValue("a third page arrived", "third")
	p.callTool(t, "close_page", third)
	wantValue("it was closed", "first")

	// A script that submits a form moves the page like a click does.
	p.callTool(t, "evaluate", map[string]any{"page_id": first, "script": `document.forms[0].submit()`})
	if r := p.callTool(t, "query", map[string]any{"url": ts.URL + "/done", "selector": "p"}); !strings.Contains(r.Text(), "saved first") {
		t.Errorf("the result of the form is not found by its URL: %s", r.Text())
	}
}
