package page

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
)

// lanTest has a server that counts as public and one that counts as private.
type lanTest struct {
	public, lan string
	fetcher     *network.Fetcher

	mu   sync.Mutex
	hits []string // requests that reached the private server
}

func (l *lanTest) reached() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.hits, " ")
}

// newLANTest serves html at / of both servers. LAN in it stands for the URL of
// the private server.
func newLANTest(t *testing.T, html string) *lanTest {
	t.Helper()
	l := &lanTest{}
	page := func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, "<html><title>start</title>"+strings.ReplaceAll(html, "LAN", l.lan))
		case "/redirect":
			http.Redirect(w, r, l.lan+"/x", http.StatusFound)
		case "/lib.js":
			fmt.Fprint(w, `document.title = "lib"`)
		default:
			fmt.Fprint(w, "<html><title>"+r.URL.Path+"</title>")
		}
	}
	lan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/favicon.ico" {
			l.mu.Lock()
			l.hits = append(l.hits, r.Method+r.URL.Path)
			l.mu.Unlock()
		}
		page(w, r)
	}))
	t.Cleanup(lan.Close)
	public := httptest.NewServer(http.HandlerFunc(page))
	t.Cleanup(public.Close)
	l.lan, l.public = lan.URL, public.URL
	addr := netip.MustParseAddrPort(lan.Listener.Addr().String())
	l.fetcher = network.NewFetcher(&network.FetcherOptions{
		IsPrivate: func(ap netip.AddrPort) bool { return ap == addr },
	})
	return l
}

func (l *lanTest) open(t *testing.T, url string, scripts bool) (p *Page, console *bytes.Buffer) {
	t.Helper()
	console = &bytes.Buffer{}
	p = New(&Options{Fetcher: l.fetcher, EnableScripts: scripts, VMOptions: []js.Option{js.WithWriter(console)}})
	t.Cleanup(func() { p.Close() })
	if err := p.Navigate(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	return p, console
}

func TestScriptsOfPublicPageCannotReachLAN(t *testing.T) {
	tests := []struct {
		name, html string
	}{
		{"script file", `<script src="LAN/lib.js"></script>`},
		{"script file behind redirect", `<script src="/redirect"></script>`},
		{"src set by a script", `<script>document.getElementById("s").setAttribute("src", "LAN/lib.js")</script><script id="s" src="/none.js"></script>`},
		{"location", `<script>location.href = "LAN/x"</script>`},
		{"location behind redirect", `<script>location.href = "/redirect"</script>`},
		{"timer", `<script>setTimeout(function() { location = "LAN/x" }, 5)</script>`},
		{"form.submit", `<form method="post" action="LAN/x"></form><script>document.forms[0].submit()</script>`},
		{"click by a script", `<a id="a" href="LAN/x"></a><script>document.getElementById("a").click()</script>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLANTest(t, tt.html)
			p, console := l.open(t, l.public+"/", true)
			if hits := l.reached(); hits != "" {
				t.Errorf("private server got %s", hits)
			}
			// The page stays usable, and the log says what happened.
			if p.URL() != l.public+"/" || p.Document().Title() != "start" {
				t.Errorf("at %s %q", p.URL(), p.Document().Title())
			}
			if !strings.Contains(console.String(), "private address") {
				t.Errorf("console = %q", console)
			}
		})
	}
}

// Looking at a value runs its getters, which is not what the caller asked for.
func TestGettersOfPublicPageCannotReachLAN(t *testing.T) {
	const trap = `({get x() { location.href = "LAN/x"; return 1 }})`
	l := newLANTest(t, trap)
	script := strings.ReplaceAll(trap, "LAN", l.lan)
	ctx := context.Background()
	for name, look := range map[string]func(p *Page) error{
		"evaluate": func(p *Page) error {
			_, _, err := p.Evaluate(ctx, script)
			return err
		},
		"console": func(p *Page) error {
			_, _, err := p.Evaluate(ctx, `console.log(`+script+`)`)
			return err
		},
		"exception": func(p *Page) error {
			_, _, err := p.Evaluate(ctx, `throw {toString: function() { `+script+`.x }}`)
			if err == nil {
				return errors.New("no exception")
			}
			return nil
		},
		"CDP client": func(p *Page) error {
			_, err := p.Run(ctx, 0, func(vm *js.VM) error {
				return vm.GuardPage(ctx, func() error {
					v, err := vm.EvalRaw(script)
					vm.Describe(v)
					return err
				})
			})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, console := l.open(t, l.public+"/", true)
			if err := look(p); err != nil {
				t.Fatal(err)
			}
			// A failed action does not navigate at all.
			if hits := l.reached(); hits != "" || name != "exception" && !strings.Contains(console.String(), "private address") {
				t.Errorf("private server got %q, console = %q", hits, console)
			}
		})
	}
}

// What the caller asks for is not restricted.
func TestCallerCanReachLAN(t *testing.T) {
	const html = `<a id="link" href="LAN/x">x</a>
		<form method="post" action="LAN/x"><input id="in" name="q"><button id="send">go</button></form>
		<button id="handler" onclick="location.href = 'LAN/x'">x</button>
		<button id="later" onclick="setTimeout(function() { location.href = 'LAN/x' }, 5)">x</button>
		<b id="press" onmousedown="location.href = 'LAN/x'">x</b>
		<input id="oninput" oninput="location.href = 'LAN/x'">`
	ctx := context.Background()
	click := func(sel string) func(*testing.T, *Page) (bool, error) {
		return func(t *testing.T, p *Page) (bool, error) { return p.Click(ctx, find(t, p, sel)) }
	}
	eval := func(script string) func(*testing.T, *Page) (bool, error) {
		return func(_ *testing.T, p *Page) (bool, error) {
			_, navigated, err := p.Evaluate(ctx, script)
			return navigated, err
		}
	}
	tests := []struct {
		name string
		act  func(*testing.T, *Page) (bool, error)
		want string
	}{
		{"link", click("#link"), "GET/x"},
		{"send button", click("#send"), "POST/x"},
		{"submit", func(t *testing.T, p *Page) (bool, error) { return p.Submit(ctx, find(t, p, "#in")) }, "POST/x"},
		{"click handler", click("#handler"), "GET/x"},
		{"evaluate", eval(`document.getElementById("link").click()`), "GET/x"},
		{"script of a CDP client", func(_ *testing.T, p *Page) (bool, error) {
			return p.Run(ctx, 0, func(vm *js.VM) error {
				return vm.Guard(ctx, func() error {
					_, err := vm.EvalRaw(`document.getElementById("link").click()`)
					return err
				})
			})
		}, "GET/x"},
		{"mouse button pressed by a CDP client", func(t *testing.T, p *Page) (bool, error) {
			return p.Run(ctx, 0, func(vm *js.VM) error { return vm.DispatchMouse(ctx, find(t, p, "#press"), "mousedown") })
		}, "GET/x"},
		// These are up to the page, not to the caller.
		{"timer after click", click("#later"), ""},
		{"input handler", func(t *testing.T, p *Page) (bool, error) { return p.Fill(ctx, find(t, p, "#oninput"), "a") }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLANTest(t, html)
			p, _ := l.open(t, l.public+"/", true)
			navigated, err := tt.act(t, p)
			if err != nil || navigated != (tt.want != "") {
				t.Errorf("navigated = %v, err = %v", navigated, err)
			}
			if hits := l.reached(); hits != tt.want {
				t.Errorf("private server got %q, want %q", hits, tt.want)
			}
		})
	}

	t.Run("URL", func(t *testing.T) {
		l := newLANTest(t, "")
		l.open(t, l.public+"/redirect", true)
		if hits := l.reached(); hits != "GET/x" {
			t.Errorf("private server got %q", hits)
		}
	})
	t.Run("timer of evaluate on a static page", func(t *testing.T) {
		l := newLANTest(t, html)
		p, _ := l.open(t, l.public+"/", false)
		if navigated, err := eval(`setTimeout(function() { location.href = "`+l.lan+`/x" }, 5)`)(t, p); err != nil || !navigated {
			t.Errorf("navigated = %v, err = %v", navigated, err)
		}
	})
}

// A page on the private network, such as a development server, may use it.
func TestScriptsOfLANPageCanReachLAN(t *testing.T) {
	l := newLANTest(t, `<script src="/lib.js"></script><script>if (document.title === "lib") location.href = "/x"</script>`)
	p, _ := l.open(t, l.lan+"/", true)
	if p.URL() != l.lan+"/x" || l.reached() != "GET/ GET/lib.js GET/x" {
		t.Errorf("at %s, private server got %s", p.URL(), l.reached())
	}
	// That ends when the page moves to a public one.
	l = newLANTest(t, `<script>location.href = "LAN/x"</script>`)
	p, _ = l.open(t, l.lan+"/x", true)
	if err := p.Navigate(context.Background(), l.public+"/"); err != nil {
		t.Fatal(err)
	}
	if hits := l.reached(); hits != "GET/x" {
		t.Errorf("private server got %q", hits)
	}
}
