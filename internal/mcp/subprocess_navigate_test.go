package mcp_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestSubprocess_BuyThroughForm drives the real binary: page scripts run, their
// console output stays out of the protocol, and a form leads to its result.
func TestSubprocess_BuyThroughForm(t *testing.T) {
	var orders atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "cart", Value: "1", Path: "/"})
		fmt.Fprintf(w, `<html><head><title>店</title></head><body>
			<p id="count">注文 %d 件</p><p id="js">no script</p>
			<form method="post" action="/buy"><input name="qty" value="1"><button id="go">買う</button></form>
			<script>console.log("hello from the page"); document.getElementById("js").textContent = "script ran";</script>
			</body></html>`, orders.Load())
	})
	mux.HandleFunc("POST /buy", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("cart"); err != nil {
			http.Error(w, "no cart", http.StatusForbidden)
			return
		}
		orders.Add(1)
		fmt.Fprintf(w, `<html><head><title>完了</title></head><body><p>%s 個 注文しました</p><a id="back" href="/">戻る</a></body></html>`, r.FormValue("qty"))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	call := func(tool string, args map[string]any, want ...string) string {
		t.Helper()
		result := p.callTool(t, tool, args)
		text := result.Content[0].Text
		for _, w := range want {
			if result.IsError || !strings.Contains(text, w) {
				t.Fatalf("%s %v: lacks %q (error=%v):\n%s", tool, args, w, result.IsError, text)
			}
		}
		return text
	}

	home, buy := ts.URL+"/", ts.URL+"/buy"
	call("browse", map[string]any{"url": home}, "script ran", "注文 0 件")
	call("evaluate", map[string]any{"url": home, "script": `console.log("noise"); 1 + 1`}, "2")
	call("interact", map[string]any{"url": home, "selector": "input", "action": "fill", "value": "3"}, "filled")
	call("interact", map[string]any{"url": home, "selector": "#go", "action": "click"}, "clicked", "navigated: "+buy, "status: 200", "title: 完了")
	// The result of a POST can be read again without ordering again.
	call("browse", map[string]any{"url": buy}, "3 個 注文しました")
	// The page that was left is loaded afresh, not served from the cache.
	call("browse", map[string]any{"url": home}, "注文 1 件")
	call("interact", map[string]any{"url": buy, "selector": "#back", "action": "click"}, "navigated: "+home)
	call("evaluate", map[string]any{"url": home, "script": `document.forms[0].submit(); "sent"`}, "sent", "navigated: "+buy)
	if n := orders.Load(); n != 2 {
		t.Errorf("server received %d orders, want 2", n)
	}
}
