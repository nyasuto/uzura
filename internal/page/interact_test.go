package page

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
)

func newPage() *Page { return newPageWith(true) }

func newPageWith(scripts bool) *Page {
	return New(&Options{
		Fetcher:       network.NewFetcher(&network.FetcherOptions{EnableCookies: true}),
		EnableScripts: scripts,
	})
}

func open(t *testing.T, url string) *Page {
	t.Helper()
	return openWith(t, url, true)
}

func openWith(t *testing.T, url string, scripts bool) *Page {
	t.Helper()
	p := newPageWith(scripts)
	t.Cleanup(func() { p.Close() })
	if err := p.Navigate(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	return p
}

func find(t *testing.T, p *Page, sel string) *dom.Element {
	t.Helper()
	el, err := p.Document().QuerySelector(sel)
	if err != nil || el == nil {
		t.Fatalf("no element %q in %s (%v)", sel, dom.Serialize(p.Document()), err)
	}
	return el
}

func serveHTML(pages map[string]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".txt") {
			w.Header().Set("Content-Type", "text/plain")
		} else {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		fmt.Fprint(w, body)
	}))
}

func TestScriptsRunOnNavigate(t *testing.T) {
	srv := serveHTML(map[string]string{
		"/":         `<p id="m">old</p><script src="lib.js"></script><script>setTimeout(function() { document.getElementById("m").textContent = word; }, 5)</script>`,
		"/lib.js":   `var word = "new";`,
		"/note.txt": `<p id="m">old</p><script>document.getElementById("m").textContent = "new"</script>`,
	})
	defer srv.Close()

	if got := find(t, open(t, srv.URL+"/"), "#m").TextContent(); got != "new" {
		t.Errorf("html page: %q, want %q", got, "new")
	}
	if got := find(t, open(t, srv.URL+"/note.txt"), "#m").TextContent(); got != "old" {
		t.Errorf("plain text must not run scripts, got %q", got)
	}

	p := New(nil)
	defer p.Close()
	if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if got := find(t, p, "#m").TextContent(); got != "old" {
		t.Errorf("by default: %q, want %q", got, "old")
	}
}

func TestVMFollowsNavigation(t *testing.T) {
	srv := serveHTML(map[string]string{"/a": `<title>A</title><script>var a = 1</script>`, "/b": `<title>B</title>`})
	defer srv.Close()
	p := open(t, srv.URL+"/a")
	if err := p.Navigate(context.Background(), srv.URL+"/b"); err != nil {
		t.Fatal(err)
	}
	if v, err := p.VM().Eval(`document.title + typeof a + location.pathname`); err != nil || v != "Bundefined/b" {
		t.Errorf("VM sees %v (%v), want the new page only", v, err)
	}
}

func TestScriptNavigation(t *testing.T) {
	srv := serveHTML(map[string]string{
		"/start": `<script>location.replace("/end")</script>`,
		"/end":   `<title>End</title>`,
	})
	defer srv.Close()
	if p := open(t, srv.URL+"/start"); p.URL() != srv.URL+"/end" {
		t.Errorf("URL = %s", p.URL())
	}
}

// TestShop logs in and buys something the way a visitor does: POST, redirect,
// cookies and relative links all have to work together.
func TestShop(t *testing.T) {
	for _, scripts := range []bool{false, true} {
		t.Run(fmt.Sprintf("scripts=%v", scripts), func(t *testing.T) { testShop(t, scripts) })
	}
}

func testShop(t *testing.T, scripts bool) {
	var orders []string
	var origin, site string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<html><form method="post"><input name="who"><button>入る</button></form></html>`)
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "who", Value: r.FormValue("who"), Path: "/"})
		http.Redirect(w, r, "/shop/", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /shop/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<html><a href="apple">りんご</a></html>`)
	})
	mux.HandleFunc("GET /shop/apple", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<html><form method="post" action="/buy"><input type="hidden" name="item" value="りんご"><input name="qty" value="1"><button>買う</button></form></html>`)
	})
	mux.HandleFunc("POST /buy", func(w http.ResponseWriter, r *http.Request) {
		who, err := r.Cookie("who")
		if err != nil {
			http.Error(w, "login first", http.StatusForbidden)
			return
		}
		origin, site = r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
		orders = append(orders, who.Value+" "+r.FormValue("item")+" "+r.FormValue("qty"))
		fmt.Fprint(w, `<html><p id="ok">注文しました</p></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx := context.Background()
	p := openWith(t, srv.URL+"/login", scripts)
	step := func(name string, navigated bool, err error, want bool) {
		t.Helper()
		if err != nil || navigated != want {
			t.Fatalf("%s: navigated = %v, err = %v", name, navigated, err)
		}
	}
	nav, err := p.Fill(ctx, find(t, p, "input"), "aoi")
	step("fill name", nav, err, false)
	nav, err = p.Click(ctx, find(t, p, "button"))
	step("login", nav, err, true)
	nav, err = p.Click(ctx, find(t, p, "a"))
	step("open item", nav, err, true)
	nav, err = p.Fill(ctx, find(t, p, "input[name=qty]"), "2")
	step("fill quantity", nav, err, false)
	nav, err = p.Submit(ctx, find(t, p, "input[name=qty]"))
	step("buy", nav, err, true)

	if got := strings.Join(orders, "; "); got != "aoi りんご 2" {
		t.Errorf("orders = %q", got)
	}
	find(t, p, "#ok")
	if p.URL() != srv.URL+"/buy" || origin != srv.URL || site != "same-origin" {
		t.Errorf("URL = %s, Origin = %s, Sec-Fetch-Site = %s", p.URL(), origin, site)
	}
}

func TestCrossSiteFormIsLabeled(t *testing.T) {
	got := make(http.Header)
	target := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			got = r.Header.Clone()
		}
	}))
	defer target.Close()
	other := strings.Replace(target.URL, "127.0.0.1", "localhost", 1) // another port alone is the same site
	srv := serveHTML(map[string]string{"/": `<form method="post" action="` + other + `/buy"></form><script>document.forms[0].submit()</script>`})
	defer srv.Close()

	open(t, srv.URL+"/?secret=1")
	if got.Get("Sec-Fetch-Site") != "cross-site" || got.Get("Origin") != srv.URL || got.Get("Referer") != srv.URL+"/" {
		t.Errorf("headers = %v", got)
	}
}

func TestInterceptorSeesScripts(t *testing.T) {
	srv := serveHTML(map[string]string{"/": `<p id="m">old</p><script src="/ad.js"></script>`, "/ad.js": `document.getElementById("m").textContent = "ad"`})
	defer srv.Close()
	p := newPage()
	defer p.Close()
	p.OnRequest(func(r *Request) {
		if strings.HasSuffix(r.URL, "/ad.js") {
			r.Abort("")
		} else {
			r.Continue()
		}
	})
	if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if got := find(t, p, "#m").TextContent(); got != "old" {
		t.Errorf("blocked script ran: %q", got)
	}
}

func TestInterceptorReplacesScripts(t *testing.T) {
	srv := serveHTML(map[string]string{"/": `<script src="/a.js"></script>`})
	defer srv.Close()
	p := newPage()
	defer p.Close()
	p.OnRequest(func(r *Request) {
		if strings.HasSuffix(r.URL, "/a.js") {
			r.Fulfill(FulfillOption{Body: []byte(`document.title = "replaced"`)})
		} else {
			r.Continue()
		}
	})
	if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if got := p.Document().Title(); got != "replaced" {
		t.Errorf("title = %q", got)
	}
}

func TestFulfilledPageSendsNoHints(t *testing.T) {
	hit := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { hit <- r.URL.Path }))
	defer srv.Close()
	p := newPage()
	defer p.Close()
	p.OnRequest(func(r *Request) {
		r.Fulfill(FulfillOption{Body: []byte(`<link rel="stylesheet" href="/a.css">`)})
	})
	if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	select {
	case path := <-hit:
		t.Errorf("a fulfilled page must not touch the network, got %s", path)
	case <-time.After(200 * time.Millisecond):
	}
}

// A navigation that takes long must not replace the page that the caller went
// to in the meantime.
func TestLaterNavigationWins(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "<title>%s</title>", r.URL.Path)
		if r.URL.Path == "/slow" {
			fmt.Fprint(w, `<script>console.log("started"); /(?=a)^(a+)+$/.test("a".repeat(60) + "b")</script>`)
		}
	}))
	defer srv.Close()
	// Nothing interrupts the match, so /next is there before /slow is done.
	started := make(chan struct{})
	p := New(&Options{EnableScripts: true})
	defer p.Close()
	p.SetConsoleObserver(func(*js.VM, string, []goja.Value) { close(started) })
	slow := make(chan error, 1)
	go func() { slow <- p.Navigate(context.Background(), srv.URL+"/slow") }()
	<-started
	if err := p.Navigate(context.Background(), srv.URL+"/next"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-slow:
		if !errors.Is(err, ErrSuperseded) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the slow page is still loading")
	}
	if got := p.Document().Title(); got != "/next" || p.StrandedBy() != nil {
		t.Errorf("title = %s, stranded by %v", got, p.StrandedBy())
	}
}
