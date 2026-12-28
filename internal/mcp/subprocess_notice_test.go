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

// TestSubprocess_Notice checks that a page that is not what the caller expects
// is announced in an item of its own, and that ordinary pages have none.
func TestSubprocess_Notice(t *testing.T) {
	mux := http.NewServeMux()
	page := func(path string, status int, header, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if name, value, ok := strings.Cut(header, ": "); ok {
				w.Header().Set(name, value)
			}
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		})
	}
	const app = `<script src="/app.js"></script>`
	page("/ok", 200, "", `<p>本文</p>`)
	page("/down", 500, "", `<p>不調です</p>`)
	page("/old", 302, "Location: /ok", "")
	page("/lost", 302, "Location: /gone", "")
	page("/gone", 404, "", `<p>ありません</p>`)
	page("/challenge", 403, "Cf-Mitigated: challenge", `<noscript>Enable JavaScript and cookies to continue</noscript>`+app)
	page("/widget", 200, "", `<p>ログイン</p><script src="https://challenges.cloudflare.com/turnstile/v0/api.js"></script>`)
	page("/app", 200, "", `<div id="root"></div>`+app)
	page("/menu-app", 200, "", `<header><select id="lang"><option>English</option></select></header><div id="root"></div>`+app)
	page("/header", 200, "", `<header>My App</header><noscript>JavaScriptを有効にしてください</noscript>`+app)
	page("/module", 200, "", `<div id="root"></div><script type="module" src="/app.js"></script>`)
	page("/fills", 200, "", `<p id="p"></p><script>document.getElementById("p").textContent = "script ran"</script>`)
	page("/form", 200, "", `<form><input name="q" placeholder="検索"></form>`+app)
	page("/spinner", 200, "", `<h1>一覧</h1><a href="/ok">本文へ</a><div class="spinner">Loading...</div>`+app)
	page("/loading", 200, "", `<h1>My App</h1><p>Loading...</p>`+app)
	const asks = `<noscript>JavaScriptを有効にしてください</noscript>` + app
	page("/closed", 200, "", `<h1>お知らせ</h1><p>本日は臨時休業いたします。</p>`+asks)
	page("/closed-spinner", 200, "", `<h1>図書館からのお知らせ</h1><p>館内の設備点検のため、明日は終日休館します。ご不便をおかけしますが、よろしくお願いします。</p>
		<div class="spinner">Loading...</div>`+app)
	page("/login", 200, "", `<h1>ログイン</h1><form><input name="id"><input type="password" name="pw"><button>送信</button></form>`+asks)
	page("/shell", 200, "", `<header>Acme Store
		<nav><a href="/">Products</a> <a href="/pricing">Pricing</a> <a href="/docs">Docs</a></nav> <button>Menu</button></header>
		<main id="main"></main><footer>© 2026 Acme Inc. All rights reserved. <a href="/terms">Terms</a></footer>`+asks)
	page("/shell-loading", 200, "", `<a href="#main">Skip to content</a><header><a href="/">Acme Store</a></header><main>

			Loading...
		</main>`+app)
	page("/blank", 200, "", ``)
	mux.HandleFunc("/app.js", func(http.ResponseWriter, *http.Request) {})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	const (
		tryJS = "needs js: little content without the page's scripts, try js: true"
		lacks = "needs js: no content, the page's scripts may need features Uzura lacks (ES modules, fetch)"
	)
	tests := []struct {
		path   string
		js     bool
		notice string
		body   string
	}{
		{"/ok", false, "", "本文"},
		{"/down", false, "status: 500", "不調です"},
		{"/old", false, "redirected: " + ts.URL + "/ok", "本文"},
		{"/lost", false, "status: 404\nredirected: " + ts.URL + "/gone", "ありません"},
		{"/challenge", false, "status: 403\nblocked: bot protection (Cloudflare) answered instead of the page", ""},
		{"/widget", false, "", "ログイン"},
		{"/app", false, tryJS, ""},
		{"/menu-app", false, tryJS, "English"},
		{"/app", true, lacks, ""},
		{"/header", false, tryJS, "My App"},
		{"/header", true, "", "My App"},
		{"/module", false, lacks, ""},
		{"/module", true, lacks, ""},
		{"/fills", false, tryJS, ""},
		{"/fills", true, "", "script ran"},
		{"/form", false, "", ""},
		{"/spinner", false, "", "本文へ"},
		{"/loading", false, tryJS, "My App"},
		{"/closed", false, "", "休業"},
		{"/closed-spinner", false, "", "休館"},
		{"/closed-spinner", true, "", "休館"},
		{"/login", false, "", "ログイン"},
		{"/shell", false, tryJS, "Acme Store"},
		{"/shell-loading", false, tryJS, "Loading"},
		{"/shell-loading", true, lacks, "Loading"},
		{"/blank", false, "", ""},
	}
	p := startMCP(t)
	p.initialize(t)
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s js=%v", tt.path, tt.js), func(t *testing.T) {
			// browse comes first: it is the one that loads the page.
			for _, tool := range []string{"browse", "semantic_tree", "query", "evaluate"} {
				result := p.callTool(t, tool, map[string]any{
					"url": ts.URL + tt.path, "js": tt.js, "selector": "body", "script": "1 + 1",
				})
				if result.IsError || len(result.Content) == 0 {
					t.Fatalf("%s: %+v", tool, result)
				}
				notice, body := "", result.Content[0].Text
				if len(result.Content) == 2 {
					notice, body = body, result.Content[1].Text
				}
				if tool == "browse" { // only browse returns the ID of the page
					id, rest, _ := strings.Cut(notice, "\n")
					if !strings.HasPrefix(id, "page_id: ") {
						t.Errorf("browse returned no page ID: %q", notice)
					}
					notice = rest
				}
				if notice != tt.notice {
					t.Errorf("%s: notice %q, want %q", tool, notice, tt.notice)
				}
				if (tool == "browse" || tool == "query") && !strings.Contains(body, tt.body) {
					t.Errorf("%s: %q lacks %q", tool, body, tt.body)
				}
			}
		})
	}

	t.Run("json stays valid", func(t *testing.T) {
		result := p.callTool(t, "browse", map[string]any{"url": ts.URL + "/challenge", "format": "json"})
		if n := len(result.Content); n != 2 || !json.Valid([]byte(result.Content[1].Text)) {
			t.Errorf("%d items: %+v", n, result.Content)
		}
	})
}

// TestSubprocess_ScriptsLeadNowhere checks that a form that was sent is not
// reported as failed because the script of the result page is. The caller would
// send it again.
func TestSubprocess_ScriptsLeadNowhere(t *testing.T) {
	var orders atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<form method="post" action="/order"><button>buy</button></form>`)
	})
	mux.HandleFunc("/order", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<title>order %d</title><p>thank you</p><script>location.href = "/dead"</script>`, orders.Add(1))
	})
	mux.HandleFunc("/long", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<title>x</title><script>location.href = "/dead?" + "a".repeat(100000)</script>`)
	})
	mux.HandleFunc("/dead", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	notice := "not followed: the page's scripts tried to go on to " + ts.URL + "/dead: EOF"
	click := p.callTool(t, "interact", map[string]any{"url": ts.URL + "/", "js": true, "selector": "button", "action": "click"})
	if want := "clicked\nnavigated: " + ts.URL + "/order\njs: true\nstatus: 200\ntitle: order 1\n" + notice; click.IsError || click.Text() != want {
		t.Errorf("interact: %q, want %q", click.Text(), want)
	}
	c := p.callTool(t, "browse", map[string]any{"url": ts.URL + "/order", "js": true}).Content
	if len(c) != 2 || !strings.HasSuffix(c[0].Text, "\n"+notice) || !strings.Contains(c[1].Text, "thank you") || orders.Load() != 1 {
		t.Errorf("browse: %+v, %d orders", c, orders.Load())
	}

	// The page decides on the URL, so it must not be able to fill the notice.
	c = p.callTool(t, "browse", map[string]any{"url": ts.URL + "/long", "js": true}).Content
	if len(c) != 2 || !strings.Contains(c[0].Text, "not followed") || len(c[0].Text) > 600 {
		t.Errorf("notice about a long URL: %.700q", c[0].Text)
	}
}

// TestSubprocess_NoticeAfterNavigation checks that a link to an unreadable page
// is reported by the action that followed it.
func TestSubprocess_NoticeAfterNavigation(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<a href="/guarded">in</a>`)
	})
	mux.HandleFunc("/guarded", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Amzn-Waf-Action", "captcha")
		w.WriteHeader(http.StatusMethodNotAllowed)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	want := "navigated: " + ts.URL + "/guarded\nstatus: 405\ntitle: \nblocked: bot protection (AWS WAF) answered instead of the page"
	click := p.callTool(t, "interact", map[string]any{"url": ts.URL + "/", "selector": "a", "action": "click"})
	if got := click.Text(); got != "clicked\n"+want {
		t.Errorf("interact: %q", got)
	}
	script := map[string]any{"url": ts.URL + "/", "script": `document.querySelector("a").click()`, "format": "markdown"}
	if got := p.callTool(t, "evaluate", script).Content[0].Text; got != want {
		t.Errorf("evaluate: %q", got)
	}
}
