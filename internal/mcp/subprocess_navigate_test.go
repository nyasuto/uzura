package mcp_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestSubprocess_BuyThroughForm drives the real binary with page scripts
// enabled: they run, their console output stays out of the protocol, and a form
// leads to its result.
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
		args["js"] = true
		result := p.callTool(t, tool, args)
		text := result.Text()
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
	call("interact", map[string]any{"url": home, "selector": "#go", "action": "click"}, "clicked", "navigated: "+buy, "js: true", "status: 200", "title: 完了")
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

// TestSubprocess_StaticByDefault checks that no code of a page runs unless the
// caller asks for it, that links and forms work anyway, and that the static
// page and the one with scripts are kept apart.
func TestSubprocess_StaticByDefault(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<html><head><title>店</title></head><body><p id="js">static</p>
			<form method="post" action="/buy" onsubmit="return false"><input name="qty"
				oninput="document.getElementById('js').textContent = 'attribute ran'"><button id="go">買う</button></form>
			<script>document.getElementById("js").textContent = "script ran";</script>
			</body></html>`)
	})
	mux.HandleFunc("POST /buy", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<html><head><title>完了</title></head><body><p>%s 個</p></body></html>`, r.FormValue("qty"))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	home, buy := ts.URL+"/", ts.URL+"/buy"
	fill := func(value string) map[string]any {
		return map[string]any{"url": home, "selector": "input", "action": "fill", "value": value}
	}
	click := map[string]any{"url": home, "selector": "#go", "action": "click"}
	value := `document.querySelector("input").value`
	steps := []struct {
		tool string
		args map[string]any
		js   bool
		want string
	}{
		{"browse", map[string]any{"url": home}, false, "static"},
		{"browse", map[string]any{"url": home}, true, "script ran"},
		{"interact", fill("3"), false, "filled"},
		{"browse", map[string]any{"url": home}, false, "static"},
		{"evaluate", map[string]any{"url": home, "script": value}, false, "3"},
		{"query", map[string]any{"url": home, "selector": "#js"}, true, "script ran"},
		{"interact", fill("5"), true, "filled"},
		{"query", map[string]any{"url": home, "selector": "#js"}, true, "attribute ran"},
		{"interact", click, true, "clicked"}, // canceled by onsubmit
		{"browse", map[string]any{"url": home}, true, "attribute ran"},
		{"interact", click, false, "clicked\nnavigated: " + buy + "\nstatus: 200\ntitle: 完了"},
		{"browse", map[string]any{"url": buy}, false, "3 個"},
	}
	for i, s := range steps {
		if s.js {
			s.args["js"] = true
		} else {
			delete(s.args, "js")
		}
		result := p.callTool(t, s.tool, s.args)
		if text := result.Text(); result.IsError || !strings.Contains(text, s.want) {
			t.Fatalf("step %d, %s %v: lacks %q (error=%v):\n%s", i, s.tool, s.args, s.want, result.IsError, text)
		}
	}
}

func TestSubprocess_EveryToolTakesPageIDAndJS(t *testing.T) {
	p := startMCP(t)
	p.initialize(t)
	resp, err := p.sendRequest("tools/list", nil)
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties map[string]struct {
					Type    string `json:"type"`
					Default any    `json:"default"`
				} `json:"properties"`
				Required []string `json:"required"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(resp.Result, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 6 {
		t.Errorf("%d tools, want 6", len(list.Tools))
	}
	for _, tool := range list.Tools {
		if id := tool.InputSchema.Properties["page_id"]; id.Type != "string" {
			t.Errorf("%s: page_id = %+v, want a string", tool.Name, id)
		}
		if tool.Name == "close_page" {
			continue // the only one that does not open pages
		}
		if js := tool.InputSchema.Properties["js"]; js.Type != "boolean" || js.Default != false {
			t.Errorf("%s: js = %+v, want an optional boolean that is false by default", tool.Name, js)
		}
		if strings.Contains(strings.Join(tool.InputSchema.Required, " "), "js") {
			t.Errorf("%s requires js", tool.Name)
		}
	}
}
