package uzura_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/nyasuto/uzura"
)

// newSite starts a site where /home greets the user who logged in at /login.
func newSite(t *testing.T) (url string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<title>Login</title><form method="post">
			<input id="user" name="user" required aria-label="User">
			<select name="lang"><option value="ja">日本語</option><option value="en">English</option></select>
			<button>Go</button></form>
			<button id="off" disabled>Off</button><p>text</p>`)
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: r.FormValue("user") + "-" + r.FormValue("lang"), Path: "/"})
		http.Redirect(w, r, "/home", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /home", func(w http.ResponseWriter, r *http.Request) {
		user := "nobody"
		if c, err := r.Cookie("session"); err == nil {
			user = c.Value
		}
		fmt.Fprintf(w, `<title> Home </title><p id="who">%s</p><a href="/list">List</a>
			<script>document.getElementById("who").textContent += " (js)"; console.log("noise")</script>`, user)
	})
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<ul><li><a href="/1">one</a></li><li><a href="/2">two</a></li><li>none</li></ul>`)
	})
	mux.HandleFunc("GET /remover", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<button id="a" onclick="this.parentNode.removeChild(document.getElementById('b'))">a</button><button id="b">b</button>`)
	})
	mux.HandleFunc("GET /menu", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<select onchange="location.href = this.value"><option>/home</option><option>/list</option></select>`)
	})
	mux.HandleFunc("GET /gone", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<title>x</title><p>text</p><script>document.createElement("div").appendChild(document.documentElement)</script>`)
	})
	mux.HandleFunc("GET /loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "User-agent: *\nDisallow: /list\n")
	})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func open(t *testing.T, b *uzura.Browser, url string, opts ...uzura.PageOption) *uzura.Page {
	t.Helper()
	p, err := b.Open(t.Context(), url, opts...)
	if err != nil {
		t.Fatalf("Open(%s): %v", url, err)
	}
	return p
}

func find(t *testing.T, p *uzura.Page, selector string) *uzura.Element {
	t.Helper()
	el, err := p.Find(selector)
	if err != nil {
		t.Fatalf("Find(%s): %v", selector, err)
	}
	return el
}

func logIn(t *testing.T, b *uzura.Browser, site, user string) *uzura.Page {
	t.Helper()
	p := open(t, b, site+"/login")
	if _, err := find(t, p, "#user").Fill(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	if _, err := find(t, p, "select").Fill(t.Context(), "en"); err != nil {
		t.Fatal(err)
	}
	if navigated, err := find(t, p, "form button").Click(t.Context()); err != nil || !navigated {
		t.Fatalf("Click = %v, %v, want a navigation", navigated, err)
	}
	return p
}

func TestLogin(t *testing.T) {
	site := newSite(t)
	b := uzura.New()
	p := logIn(t, b, site, "taro")
	if got := p.ContentType(); got != "text/html; charset=utf-8" {
		t.Errorf("content type = %q", got)
	}
	if p.URL() != site+"/home" || p.StatusCode() != http.StatusOK || p.Title() != "Home" {
		t.Errorf("at %s, status %d, title %q", p.URL(), p.StatusCode(), p.Title())
	}

	tests := []struct {
		name string
		page *uzura.Page
		want string
	}{
		{"the page that logged in", p, "taro-en"},
		{"another page of the same browser", open(t, b, site+"/home"), "taro-en"},
		{"with scripts", open(t, b, site+"/home", uzura.WithScripts()), "taro-en (js)"},
		{"another browser", open(t, uzura.New(), site+"/home"), "nobody"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := find(t, tt.page, "#who").Text(); got != tt.want {
				t.Errorf("logged in as %q, want %q", got, tt.want)
			}
		})
	}
}

func TestContent(t *testing.T) {
	p := open(t, uzura.New(), newSite(t)+"/list")
	tests := []struct {
		name, got, want string
	}{
		{"Text", p.Text(), "one\ntwo\nnone"},
		{"Markdown", p.Markdown(), "/1)\n- [two]("},
		{"HTML", p.HTML(), `<li><a href="/1">one</a></li>`},
		{"SemanticTree", p.SemanticTree(0), "[list]"},
	}
	for _, tt := range tests {
		if !strings.Contains(tt.got, tt.want) {
			t.Errorf("%s = %q, want it to contain %q", tt.name, tt.got, tt.want)
		}
	}
}

// TestEmptiedPage checks that a script cannot crash the program by taking the
// root element out of its page.
func TestEmptiedPage(t *testing.T) {
	p := open(t, uzura.New(), newSite(t)+"/gone", uzura.WithScripts())
	if p.HTML() != "" {
		t.Fatalf("HTML = %q, so the script did not empty the page", p.HTML())
	}
	if got := p.Text() + p.Title() + p.SemanticTree(0); got != "" {
		t.Errorf("content = %q, want none", got)
	}
	if got := p.Markdown(); strings.Contains(got, "text") {
		t.Errorf("Markdown = %q, want no content", got)
	}
	if found, err := p.FindAll("*"); err != nil || len(found) != 0 {
		t.Errorf("FindAll = %d elements, %v", len(found), err)
	}
}

func TestSemanticTreeDepth(t *testing.T) {
	p := open(t, uzura.New(), newSite(t)+"/list")
	if full, cut := p.SemanticTree(0), p.SemanticTree(1); len(cut) >= len(full) {
		t.Errorf("a depth of 1 gives %q, the default %q", cut, full)
	}
}

func TestFind(t *testing.T) {
	p := open(t, uzura.New(), newSite(t)+"/list")
	items, err := p.FindAll("li")
	if err != nil || len(items) != 3 {
		t.Fatalf("FindAll = %d elements, %v, want 3", len(items), err)
	}
	link, err := items[1].Find("a")
	if err != nil {
		t.Fatal(err)
	}
	if href, ok := link.Attr("href"); href != "/2" || !ok || link.HTML() != `<a href="/2">two</a>` {
		t.Errorf("found %s with href %q, %v", link.HTML(), href, ok)
	}
	if value, ok := link.Attr("title"); value != "" || ok {
		t.Errorf("missing attribute = %q, %v", value, ok)
	}
	if none, err := items[2].FindAll("a"); err != nil || len(none) != 0 {
		t.Errorf("FindAll without a match = %d elements, %v", len(none), err)
	}

	tests := []struct {
		name string
		find func(string) (*uzura.Element, error)
		sel  string
		want error
	}{
		{"page", p.Find, "table", uzura.ErrNotFound},
		{"element", items[2].Find, "a", uzura.ErrNotFound},
		{"invalid", p.Find, "li[", uzura.ErrInvalidSelector},
		{"invalid in an element", items[0].Find, "a[", uzura.ErrInvalidSelector},
		{"number without a tree", p.Find, "node:1", uzura.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if el, err := tt.find(tt.sel); !errors.Is(err, tt.want) || el != nil {
				t.Errorf("Find(%q) = %v, %v, want %v", tt.sel, el, err, tt.want)
			}
		})
	}
}

func TestFindByNodeNumber(t *testing.T) {
	site := newSite(t)
	p := open(t, uzura.New(), site+"/home")
	if tree := p.SemanticTree(0); !strings.Contains(tree, "[link#1] List") {
		t.Fatalf("tree = %q", tree)
	}
	if navigated, err := find(t, p, "node:1").Click(t.Context()); err != nil || !navigated || p.URL() != site+"/list" {
		t.Fatalf("Click = %v, %v, now at %s", navigated, err, p.URL())
	}
	if _, err := p.Find("node:1"); !errors.Is(err, uzura.ErrNotFound) {
		t.Errorf("a number of the page before still works: %v", err)
	}
}

func TestFillCanNavigate(t *testing.T) {
	site := newSite(t)
	p := open(t, uzura.New(), site+"/menu", uzura.WithScripts())
	if navigated, err := find(t, p, "select").Fill(t.Context(), "/list"); err != nil || !navigated || p.URL() != site+"/list" {
		t.Errorf("Fill = %v, %v, now at %s", navigated, err, p.URL())
	}
}

func TestActionErrors(t *testing.T) {
	p := open(t, uzura.New(), newSite(t)+"/login")
	tests := []struct {
		name string
		act  func(context.Context) error
		want error
	}{
		{"disabled", func(ctx context.Context) error { _, err := find(t, p, "#off").Click(ctx); return err }, uzura.ErrDisabled},
		{"no form", func(ctx context.Context) error { _, err := find(t, p, "p").Submit(ctx); return err }, uzura.ErrNoForm},
		{"no option", func(ctx context.Context) error { _, err := find(t, p, "select").Fill(ctx, "fr"); return err }, uzura.ErrNoOption},
		{"not a field", func(ctx context.Context) error { _, err := find(t, p, "p").Fill(ctx, "x"); return err }, uzura.ErrNotFillable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.act(t.Context()); !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}

	t.Run("invalid field", func(t *testing.T) {
		navigated, err := find(t, p, "form").Submit(t.Context())
		var invalid *uzura.ValidationError
		if navigated || !errors.As(err, &invalid) || len(invalid.Fields) != 1 {
			t.Fatalf("Submit = %v, %v, want one invalid field", navigated, err)
		}
		if name, _ := find(t, p, invalid.Fields[0].Selector).Attr("name"); name != "user" || invalid.Fields[0].Message == "" {
			t.Errorf("invalid field = %+v", invalid.Fields[0])
		}
		if !strings.Contains(err.Error(), invalid.Fields[0].Message) {
			t.Errorf("the error does not say what is wrong: %v", err)
		}
	})
}

func TestStaleElement(t *testing.T) {
	site := newSite(t)
	b := uzura.New()

	t.Run("page went elsewhere", func(t *testing.T) {
		p := open(t, b, site+"/home")
		link := find(t, p, "a")
		if err := p.Goto(t.Context(), site+"/login"); err != nil {
			t.Fatal(err)
		}
		if _, err := link.Click(t.Context()); !errors.Is(err, uzura.ErrStale) {
			t.Errorf("Click error = %v, want ErrStale", err)
		}
		if link.Text() != "List" {
			t.Errorf("Text = %q, want it to be readable still", link.Text())
		}
	})
	t.Run("removed by a script", func(t *testing.T) {
		p := open(t, b, site+"/remover", uzura.WithScripts())
		p.SemanticTree(0)
		removed := find(t, p, "node:2")
		if _, err := find(t, p, "#a").Click(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := removed.Submit(t.Context()); !errors.Is(err, uzura.ErrStale) {
			t.Errorf("Submit error = %v, want ErrStale", err)
		}
		if _, err := p.Find("node:2"); !errors.Is(err, uzura.ErrStale) {
			t.Errorf("Find error = %v, want ErrStale", err)
		}
	})
}

func TestOpenErrors(t *testing.T) {
	site := newSite(t)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		b    *uzura.Browser
		ctx  context.Context
		path string
		want error
	}{
		{"robots.txt", uzura.New(uzura.WithRobots()), t.Context(), "/list", uzura.ErrRobotsDisallowed},
		{"redirects", uzura.New(), t.Context(), "/loop", uzura.ErrTooManyRedirects},
		{"canceled", uzura.New(), canceled, "/list", context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if p, err := tt.b.Open(tt.ctx, site+tt.path); !errors.Is(err, tt.want) || p != nil {
				t.Errorf("Open = %v, %v, want %v", p, err, tt.want)
			}
		})
	}

	p := open(t, uzura.New(), site+"/list")
	if err := p.Goto(t.Context(), site+"/loop"); err == nil || p.URL() != site+"/list" || p.Text() == "" {
		t.Errorf("after a failed Goto (%v) the page is at %s", err, p.URL())
	}
	if missing := open(t, uzura.New(), site+"/missing"); missing.StatusCode() != http.StatusNotFound {
		t.Errorf("status = %d, want 404", missing.StatusCode())
	}
}

func TestTimeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer ts.Close()
	start := time.Now()
	_, err := uzura.New(uzura.WithTimeout(50*time.Millisecond)).Open(t.Context(), ts.URL)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want %v", err, context.DeadlineExceeded)
	}
	if d := time.Since(start); d > 10*time.Second { // the default takes 30
		t.Errorf("took %v", d)
	}
}

func TestPublicOnly(t *testing.T) {
	site := newSite(t)
	if _, err := uzura.New(uzura.WithPublicOnly()).Open(t.Context(), site+"/list"); !errors.Is(err, uzura.ErrPrivateAddress) {
		t.Errorf("error = %v, want ErrPrivateAddress", err)
	}
}

// TestErrorsHidePasswords checks that the password in a URL stays out of logs.
func TestErrorsHidePasswords(t *testing.T) {
	site := strings.Replace(newSite(t), "http://", "http://user:s3cret@", 1)
	_, err := uzura.New().Open(t.Context(), site+"/loop")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v", err)
	}
}

// TestPagesAreFreed checks the promise that pages need not be closed: whatever a
// page starts must end by itself.
func TestPagesAreFreed(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<title>x</title><script>setInterval(function() {}, 1)</script>`)
	}))
	defer ts.Close()
	p := weak.Make(open(t, uzura.New(), ts.URL, uzura.WithScripts()))
	for deadline := time.Now().Add(20 * time.Second); p.Value() != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page is still in memory")
		}
		runtime.GC()
	}
}

// TestConsoleIsSilent checks that pages do not write to the output of the
// program.
func TestConsoleIsSilent(t *testing.T) {
	if site := os.Getenv("UZURA_TEST_SITE"); site != "" { // in the subprocess
		open(t, uzura.New(), site+"/home", uzura.WithScripts())
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConsoleIsSilent$")
	cmd.Env = append(os.Environ(), "UZURA_TEST_SITE="+newSite(t))
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "noise") {
		t.Errorf("%v, output:\n%s", err, out)
	}
}

func TestUserAgent(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.UserAgent()) }))
	defer ts.Close()
	if got := open(t, uzura.New(uzura.WithUserAgent("my-bot/1.0")), ts.URL).Text(); got != "my-bot/1.0" {
		t.Errorf("User-Agent = %q", got)
	}
}

func TestPagesInParallel(t *testing.T) {
	site := newSite(t)
	b := uzura.New()
	logIn(t, b, site, "taro")
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			p, err := b.Open(t.Context(), site+"/home", uzura.WithScripts())
			if err != nil {
				t.Error(err)
				return
			}
			if !strings.Contains(p.Text(), "taro-en (js)") {
				t.Errorf("text = %q", p.Text())
			}
		})
	}
	wg.Wait()
}
