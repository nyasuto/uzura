package mcp_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// openPage browses to url and returns the ID of the page.
func (p *mcpProcess) openPage(t *testing.T, args map[string]any) string {
	t.Helper()
	result := p.callTool(t, "browse", args)
	first, _, _ := strings.Cut(result.Content[0].Text, "\n")
	id, ok := strings.CutPrefix(first, "page_id: ")
	if result.IsError || !ok {
		t.Fatalf("browse %v returned no page ID: %+v", args, result)
	}
	return id
}

// newShop serves pages that can only be read after logging in with a form.
func newShop(t *testing.T, logins *atomic.Int32) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<title>Login</title><form method="post"><input name="user" required><button>Go</button></form>`)
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		logins.Add(1)
		http.SetCookie(w, &http.Cookie{Name: "user", Value: r.FormValue("user"), Path: "/"})
		http.Redirect(w, r, "/home", http.StatusSeeOther)
	})
	private := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie("user")
			if err != nil {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			fmt.Fprintf(w, `<title>%s</title><h1>%s of %s</h1><a href="/orders">orders</a>`, body, body, c.Value)
		}
	}
	mux.HandleFunc("GET /home", private("home"))
	mux.HandleFunc("GET /orders", private("orders"))
	mux.HandleFunc("GET /settings", private("settings"))
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts.URL
}

// TestSubprocess_PageID follows one page through a login, a link and a URL
// without naming it by anything but its ID, next to a page of another user.
func TestSubprocess_PageID(t *testing.T) {
	var logins atomic.Int32
	shop := newShop(t, &logins)
	p := startMCP(t)
	p.initialize(t)
	call := func(tool, id string, args map[string]any, want string) {
		t.Helper()
		args["page_id"] = id
		result := p.callTool(t, tool, args)
		if text := result.Text(); result.IsError || !strings.Contains(text, want) || strings.Contains(text, "page_id") {
			t.Fatalf("%s %v: want %q without the ID, got (error=%v):\n%s", tool, args, want, result.IsError, text)
		}
	}
	login := func(id, user string) {
		t.Helper()
		call("interact", id, map[string]any{"selector": "input", "action": "fill", "value": user}, "filled")
		call("evaluate", id, map[string]any{"script": `document.querySelector("input").value`}, user)
		call("interact", id, map[string]any{"selector": "button", "action": "click"}, "navigated: "+shop+"/home")
	}

	// Being sent to the login page and going on from there needs no other URL.
	taro := p.openPage(t, map[string]any{"url": shop + "/home"})
	login(taro, "taro")
	hanako := p.openPage(t, map[string]any{"url": shop + "/login"})
	if hanako == taro {
		t.Fatal("two pages have the same ID")
	}
	login(hanako, "hanako") // both pages are at /home now
	if text := p.callTool(t, "query", map[string]any{"page_id": taro, "selector": "h1"}).Text(); strings.Contains(text, "redirected") {
		t.Errorf("a caller who gave no URL is told of a redirect: %s", text)
	}

	call("query", taro, map[string]any{"selector": "h1"}, "home of taro")
	call("query", hanako, map[string]any{"selector": "h1"}, "home of hanako")

	// The node IDs of one page survive reading the tree of another one.
	call("semantic_tree", taro, map[string]any{}, "[")
	call("semantic_tree", hanako, map[string]any{}, "[")
	call("evaluate", taro, map[string]any{"script": `document.querySelector("a").click()`}, "navigated: "+shop+"/orders")
	call("browse", taro, map[string]any{}, "orders of taro")

	// browse takes the page to a URL with its cookies, and does not fetch
	// again what the page already shows.
	call("browse", taro, map[string]any{"url": shop + "/settings"}, "settings of taro")
	call("browse", taro, map[string]any{"url": shop + "/settings"}, "cached: ")
	call("browse", taro, map[string]any{"reload": true}, "settings of taro")
	call("browse", hanako, map[string]any{}, "home of hanako")

	if n := logins.Load(); n != 2 {
		t.Errorf("%d logins, want 2", n)
	}

	call("close_page", taro, map[string]any{}, "closed")
	if text := p.callTool(t, "browse", map[string]any{"url": shop + "/settings"}).Text(); !strings.Contains(text, "redirected: "+shop+"/login") {
		t.Errorf("the login outlived its page:\n%s", text)
	}
}

// TestSubprocess_PageIDNodes checks that node IDs belong to the page whose
// tree they came from.
func TestSubprocess_PageIDNodes(t *testing.T) {
	mux := http.NewServeMux()
	for _, name := range []string{"a", "b"} {
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `<a href="/from-%s">next</a>`, name)
		})
	}
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	a := p.openPage(t, map[string]any{"url": ts.URL + "/a"})
	b := p.openPage(t, map[string]any{"url": ts.URL + "/b"})
	p.callTool(t, "semantic_tree", map[string]any{"page_id": a})
	p.callTool(t, "semantic_tree", map[string]any{"page_id": b})
	click := map[string]any{"page_id": a, "selector": "node:1", "action": "click"}
	if text := p.callTool(t, "interact", click).Text(); !strings.Contains(text, "navigated: "+ts.URL+"/from-a") {
		t.Errorf("node:1 of the first page: %s", text)
	}
	if r := p.callTool(t, "interact", click); !r.IsError || !strings.Contains(r.Text(), "run semantic_tree first") {
		t.Errorf("node:1 after the page moved: %s", r.Text())
	}
}

// TestSubprocess_PageIDErrors checks that the model learns how to correct a
// call, which it can only from a tool result and not from a protocol error.
func TestSubprocess_PageIDErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<p id="p">static</p><script>document.getElementById("p").textContent = "script ran"</script>`)
	}))
	defer ts.Close()
	p := startMCP(t)
	p.initialize(t)
	static := p.openPage(t, map[string]any{"url": ts.URL})
	scripted := p.openPage(t, map[string]any{"url": ts.URL, "js": true})
	closed := p.openPage(t, map[string]any{"url": ts.URL + "/closed"})
	p.callTool(t, "close_page", map[string]any{"page_id": closed})

	type errorTest struct {
		name, tool string
		args       map[string]any
		isError    bool
		want       string
	}
	tests := []errorTest{
		{"unknown", "browse", map[string]any{"page_id": "p_unknown"}, true, "no page p_unknown: pages close after 30 minutes"},
		{"unknown with a URL", "browse", map[string]any{"page_id": "p_unknown", "url": ts.URL}, true, "no page p_unknown"},
		{"closed", "query", map[string]any{"page_id": closed, "selector": "p"}, true, "open it again with its url"},
		{"closed twice", "close_page", map[string]any{"page_id": closed}, true, "no page " + closed},
		{"both", "query", map[string]any{"page_id": static, "url": ts.URL, "selector": "p"}, true, "either page_id or url"},
		{"js on a static page", "browse", map[string]any{"page_id": static, "js": true}, true, "opened without js"},
		{"js is remembered", "browse", map[string]any{"page_id": scripted}, false, "script ran"},
		{"js by default stays static", "browse", map[string]any{"page_id": static}, false, "static"},
	}
	for _, tool := range []string{"browse", "semantic_tree", "query", "evaluate", "interact"} {
		args := map[string]any{"selector": "p", "script": "1", "action": "click"}
		tests = append(tests, errorTest{"no page for " + tool, tool, args, true, "page_id or url is required"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := p.callTool(t, tt.tool, tt.args)
			if r.IsError != tt.isError || !strings.Contains(r.Text(), tt.want) {
				t.Errorf("error=%v, want %v with %q:\n%s", r.IsError, tt.isError, tt.want, r.Text())
			}
		})
	}
}
