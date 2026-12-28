package page

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// scriptServer serves html at / and scripts/<path> at every other path. gate,
// if set, runs before a script is answered.
func scriptServer(t *testing.T, html string, scripts map[string]string, gate func(r *http.Request)) (url string, requests func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, html)
			return
		}
		src, ok := scripts[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		if gate != nil {
			gate(r)
		}
		fmt.Fprint(w, src)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/", func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Sorted(slices.Values(seen))
	}
}

// Every script is answered only once all of them were requested, and the first
// one last, so this fails if they are fetched one by one or run as they arrive.
func TestScriptsLoadInParallelAndRunInOrder(t *testing.T) {
	var missing atomic.Int32
	missing.Store(4)
	all := make(chan struct{})
	url, _ := scriptServer(t, `<p id="m"></p><script>var log = "";</script>
		<script src="/late.js" defer></script><script src="/a.js"></script><script>log += "i";</script>
		<script src="/b.js"></script><script src="/c.js"></script>
		<script defer>document.getElementById("m").textContent = log;</script>`,
		map[string]string{"/a.js": `log += "a";`, "/b.js": `log += "b";`, "/c.js": `log += "c";`, "/late.js": `log += "d";`},
		func(r *http.Request) {
			if missing.Add(-1) == 0 {
				close(all)
			}
			select {
			case <-all:
			case <-r.Context().Done(): // the page gave up on the script
			}
			if r.URL.Path == "/a.js" {
				time.Sleep(30 * time.Millisecond)
			}
		})
	start := time.Now()
	p := open(t, url)
	if got := find(t, p, "#m").TextContent(); got != "aibcd" {
		t.Errorf("order = %q, want aibcd", got)
	}
	if d := time.Since(start); d > scriptTimeout/2 {
		t.Errorf("took %v, so the scripts waited for each other", d)
	}
}

func TestPrefetchedScripts(t *testing.T) {
	scripts := map[string]string{
		"/a.js":     `out("a");`,
		"/b.js":     `out("b");`,
		"/sub/b.js": `out("sub");`,
	}
	const out = `<p id="m"></p><script>function out(s) { document.getElementById("m").textContent += s; }</script>`
	tests := []struct {
		name, html, want string
		requests         []string
	}{
		{"same script twice", `<script src="/a.js"></script><script src="a.js"></script>`, "aa", []string{"/a.js"}},
		{"failed script", `<script src="/none.js"></script><script src="ftp://x/y.js"></script><script src="/a.js"></script>`, "a", []string{"/a.js"}},
		{"base element", `<base href="/sub/"><script src="b.js"></script>`, "sub", []string{"/sub/b.js"}},
		{
			"src changed by an earlier script",
			`<script>document.getElementById("s").setAttribute("src", "/b.js");</script><script id="s" src="/a.js"></script>`,
			"b", []string{"/a.js", "/b.js"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, requests := scriptServer(t, out+tt.html, scripts, nil)
			p := open(t, url)
			if got := find(t, p, "#m").TextContent(); got != tt.want {
				t.Errorf("ran %q, want %q", got, tt.want)
			}
			// A prefetch that turned out to be unneeded may be canceled early.
			if got := requests(); len(got) > len(tt.requests) || !slices.Contains(got, tt.requests[len(tt.requests)-1]) {
				t.Errorf("requests = %v, want %v", got, tt.requests)
			}
		})
	}
}

func TestScriptFetchesAreLimited(t *testing.T) {
	var mu sync.Mutex
	active, most := 0, 0
	scripts, html := map[string]string{}, `<p id="m"></p><script>var n = 0;</script>`
	for i := range 3 * maxScriptFetches {
		path := fmt.Sprintf("/%d.js", i)
		scripts[path] = `n++;`
		html += fmt.Sprintf(`<script src=%q></script>`, path)
	}
	html += `<script>document.getElementById("m").textContent = n;</script>`
	url, _ := scriptServer(t, html, scripts, func(*http.Request) {
		mu.Lock()
		active++
		most = max(most, active)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
	})
	p := open(t, url)
	if got, want := find(t, p, "#m").TextContent(), fmt.Sprint(len(scripts)); got != want {
		t.Errorf("%s scripts ran, want %s", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if most > maxScriptFetches {
		t.Errorf("%d scripts were fetched at once, limit is %d", most, maxScriptFetches)
	}
}

// Leaving the page must not wait for the scripts that no longer run.
func TestScriptNavigationDropsPrefetch(t *testing.T) {
	url, _ := scriptServer(t, `<script>location.href = "/next.html";</script><script src="/slow.js"></script>`,
		map[string]string{"/next.html": `<p id="m">next</p>`, "/slow.js": ``},
		func(r *http.Request) {
			if r.URL.Path == "/slow.js" {
				<-r.Context().Done()
			}
		})
	start := time.Now()
	p := open(t, url)
	if got := find(t, p, "#m").TextContent(); got != "next" {
		t.Errorf("page = %q", got)
	}
	if d := time.Since(start); d > scriptTimeout/2 {
		t.Errorf("took %v", d)
	}
}

func TestVMIsCreatedOnDemand(t *testing.T) {
	const onload = `<body onload="document.title = 'loaded'"><p>x</p></body>`
	tests := []struct {
		name, html string
		disable    bool
		wantVM     bool
		wantTitle  string
	}{
		{"no code", `<title>t</title><p>x</p>`, false, false, "t"},
		{"data block", `<title>t</title><script type="application/json">{}</script>`, false, false, "t"},
		{"script", `<title>t</title><script>document.title = "ran";</script>`, false, true, "ran"},
		{"body onload", onload, false, true, "loaded"},
		{"scripts disabled", `<title>t</title><script>document.title = "ran";</script>`, true, false, "t"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serveHTML(map[string]string{"/": tt.html})
			defer srv.Close()
			p := New(&Options{EnableScripts: !tt.disable})
			defer p.Close()
			if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil {
				t.Fatal(err)
			}
			if got := p.vm != nil; got != tt.wantVM {
				t.Errorf("VM created by the load = %v, want %v", got, tt.wantVM)
			}
			if got := p.Document().Title(); got != tt.wantTitle {
				t.Errorf("title = %q, want %q", got, tt.wantTitle)
			}
			// The caller can still use the page's VM either way.
			got, _, err := p.Evaluate(context.Background(), `document.title + " " + location.href + " " + document.readyState`)
			if want := strings.Join([]string{tt.wantTitle, srv.URL + "/", "complete"}, " "); err != nil || got != want {
				t.Errorf("Evaluate = %v, %v, want %q", got, err, want)
			}
		})
	}
}

// The race detector checks that the handler, which has no lock, is never
// called for two scripts at once.
func TestInterceptorHandlesOneScriptAtATime(t *testing.T) {
	scripts, html := map[string]string{}, `<p id="m"></p><script>var n = 0;</script>`
	for i := range 2 * maxScriptFetches {
		path := fmt.Sprintf("/%d.js", i)
		scripts[path] = `n++;`
		html += fmt.Sprintf(`<script src=%q></script>`, path)
	}
	html += `<script>document.getElementById("m").textContent = n;</script>`
	url, _ := scriptServer(t, html, scripts, nil)

	p := newPage()
	defer p.Close()
	seen := 0
	p.OnRequest(func(r *Request) {
		seen++
		r.Continue()
	})
	if err := p.Navigate(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	if want := len(scripts) + 1; seen != want {
		t.Errorf("handler saw %d requests, want %d", seen, want)
	}
	if got, want := find(t, p, "#m").TextContent(), fmt.Sprint(len(scripts)); got != want {
		t.Errorf("%s scripts ran, want %s", got, want)
	}
}
