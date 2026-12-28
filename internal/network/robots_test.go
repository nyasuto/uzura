package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

func TestRobotsRules(t *testing.T) {
	const bot = "TestBot/1.0"
	tests := []struct {
		name, robots, agent, path string
		want                      bool
	}{
		{"empty file", "", bot, "/a", true},
		{"other path", "User-agent: *\nDisallow: /secret", bot, "/public", true},
		{"path", "User-agent: *\nDisallow: /secret", bot, "/secret", false},
		{"below path", "User-agent: *\nDisallow: /secret", bot, "/secret/page", false},
		{"whole site without path", "User-agent: *\nDisallow: /", bot, "", false},
		{"empty disallow", "User-agent: *\nDisallow:", bot, "/a", true},
		{"query", "User-agent: *\nDisallow: /find?q=", bot, "/find?q=x", false},
		{"no group", "Disallow: /", bot, "/a", true},
		{"windows lines and case", "USER-AGENT: testbot\r\nDISALLOW: /a\r\n", bot, "/a", false},
		{"comments and blank lines", "# all\nUser-agent: * # everyone\n\n# no\nDisallow: /a # this\n", bot, "/a", false},

		{"own group wins", "User-agent: *\nDisallow: /\n\nUser-agent: TestBot\nDisallow: /a", bot, "/b", true},
		{"own group blocks", "User-agent: TestBot\nDisallow: /a\n\nUser-agent: *\nAllow: /", bot, "/a", false},
		{"own empty group", "User-agent: *\nDisallow: /\n\nUser-agent: TestBot\nDisallow:", bot, "/a", true},
		{"shared group", "User-agent: Other\nUser-agent: TestBot\nDisallow: /a", bot, "/a", false},
		{"split group", "User-agent: TestBot\nDisallow: /a\nUser-agent: Other\nDisallow: /b\nUser-agent: TestBot\nDisallow: /c", bot, "/a", false},
		{"other agent", "User-agent: Other\nDisallow: /", bot, "/a", true},
		{"default agent", "User-agent: Mozilla\nDisallow: /a", DefaultUserAgent, "/a", false},

		{"longer allow", "User-agent: *\nDisallow: /a\nAllow: /a/b", bot, "/a/b/c", true},
		{"longer disallow", "User-agent: *\nAllow: /\nDisallow: /a", bot, "/a", false},
		{"same length", "User-agent: *\nDisallow: /a\nAllow: /a", bot, "/a", true},

		{"wildcard", "User-agent: *\nDisallow: /*/private", bot, "/u/1/private/x", false},
		{"wildcard without match", "User-agent: *\nDisallow: /*/private", bot, "/private", true},
		{"wildcards in order", "User-agent: *\nDisallow: /*b*a", bot, "/ab", true},
		{"end", "User-agent: *\nDisallow: /*.pdf$", bot, "/x.pdf.pdf", false},
		{"not at the end", "User-agent: *\nDisallow: /*.pdf$", bot, "/x.pdf?y", true},
		{"end without wildcard", "User-agent: *\nDisallow: /a$", bot, "/a", false},
		{"past end without wildcard", "User-agent: *\nDisallow: /a$", bot, "/ab", true},
		{"end used once", "User-agent: *\nDisallow: /ab*b$", bot, "/ab", true},

		{"encoded rule", "User-agent: *\nDisallow: /%E7%94%BA", bot, "/町", false},
		{"encoded path", "User-agent: *\nDisallow: /町", bot, "/%E7%94%BA", false},
		{"bad encoding", "User-agent: *\nDisallow: /100%", bot, "/100%25", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse("http://example.com" + tt.path)
			if err != nil {
				t.Fatal(err)
			}
			if got := parseRobots(tt.robots).allow(tt.agent, u); got != tt.want {
				t.Errorf("allow(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// robotsServer disallows /secret and counts the requests for robots.txt.
func robotsServer(t *testing.T, robots http.HandlerFunc) (srv *httptest.Server, asked *atomic.Int32) {
	t.Helper()
	asked = new(atomic.Int32)
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		robots(w, r)
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/secret", http.StatusFound)
	})
	mux.HandleFunc("/secret", func(http.ResponseWriter, *http.Request) { asked.Add(100) }) // told apart from robots.txt
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, asked
}

func disallowSecret(w http.ResponseWriter, _ *http.Request) {
	io.WriteString(w, "User-agent: *\nDisallow: /secret\n")
}

// Every kind of request obeys, and robots.txt is fetched once.
func TestObeyRobots(t *testing.T) {
	srv, asked := robotsServer(t, disallowSecret)
	private := func(netip.AddrPort) bool { return false }
	f := NewFetcher(&FetcherOptions{ObeyRobots: true, IsPrivate: private})
	ctx := context.Background()

	get := func(f *Fetcher, path string) error {
		resp, err := f.FetchContextWithHeaders(ctx, srv.URL+path, nil)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if err := get(f, "/public"); err != nil {
		t.Errorf("allowed page: %v", err)
	}
	start := time.Now()
	for name, err := range map[string]error{
		"page":        get(f, "/secret"),
		"redirect":    get(f, "/moved"),
		"public only": get(f.PublicOnly(), "/secret"),
		"post": func() error {
			resp, err := f.PostContext(ctx, srv.URL+"/secret", []byte("a=b"), nil)
			if err == nil {
				resp.Body.Close()
			}
			return err
		}(),
		"script": func() error { _, _, err := f.FetchScript(ctx, srv.URL+"/secret", nil); return err }(),
	} {
		if !errors.Is(err, uzerr.ErrRobotsDisallowed) {
			t.Errorf("%s: err = %v, want ErrRobotsDisallowed", name, err)
		}
	}
	f.FetchResourceHints(ctx, srv.URL, []string{"/secret"})
	if d := time.Since(start); d >= retryBaseDelay {
		t.Errorf("took %v, so a refusal was tried again", d)
	}
	if n := asked.Load(); n != 2 { // PublicOnly has connections, and rules, of its own
		t.Errorf("robots.txt and 100 x /secret requested %d times, want 2", n)
	}
}

func TestRobotsNotObeyedByDefault(t *testing.T) {
	srv, asked := robotsServer(t, disallowSecret)
	resp, err := NewFetcher(nil).Fetch(srv.URL + "/secret")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if n := asked.Load(); n != 100 {
		t.Errorf("robots.txt and 100 x /secret requested %d times, want 100", n)
	}
}

func TestRobotsAnswers(t *testing.T) {
	tests := []struct {
		name    string
		robots  http.HandlerFunc
		blocked bool
	}{
		{"missing", http.NotFound, false},
		{"redirected", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery == "" {
				http.Redirect(w, r, "/robots.txt?moved", http.StatusFound)
				return
			}
			disallowSecret(w, r)
		}, true},
		{"endless", func(w http.ResponseWriter, r *http.Request) {
			disallowSecret(w, r)
			for r.Context().Err() == nil {
				io.WriteString(w, strings.Repeat("# more\n", 1000))
			}
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := robotsServer(t, tt.robots)
			f := NewFetcher(&FetcherOptions{ObeyRobots: true, Timeout: 10 * time.Second})
			resp, err := f.Fetch(srv.URL + "/secret")
			if err == nil {
				resp.Body.Close()
			}
			if got := errors.Is(err, uzerr.ErrRobotsDisallowed); got != tt.blocked || err != nil && !got {
				t.Errorf("err = %v, want blocked: %v", err, tt.blocked)
			}
		})
	}
}

// A robots.txt that was not fetched because the caller gave up is asked for
// again.
func TestRobotsCancelled(t *testing.T) {
	var once sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, _ := robotsServer(t, func(w http.ResponseWriter, r *http.Request) {
		first := false
		once.Do(func() { first = true })
		if first {
			cancel()
			<-r.Context().Done()
			return
		}
		disallowSecret(w, r)
	})
	f := NewFetcher(&FetcherOptions{ObeyRobots: true})
	if _, err := f.FetchContext(ctx, srv.URL+"/secret"); !errors.Is(err, context.Canceled) { //nolint:bodyclose // fails
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if _, err := f.Fetch(srv.URL + "/secret"); !errors.Is(err, uzerr.ErrRobotsDisallowed) { //nolint:bodyclose // fails
		t.Errorf("err = %v, want ErrRobotsDisallowed", err)
	}
}
