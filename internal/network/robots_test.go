package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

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
	public := func(netip.AddrPort) bool { return false }
	f := NewFetcher(&FetcherOptions{ObeyRobots: true, IsPrivate: public})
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
		"error text":  get(f, "/secret?EOF"), // is no broken connection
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
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			disallowSecret(w, r) // an error page is not read
		}
	}
	const (
		allowed = iota
		disallowed
		unknown // the rules could not be read, so nothing is requested
	)
	tests := []struct {
		name   string
		robots http.HandlerFunc
		want   int
	}{
		{"missing", status(http.StatusNotFound), allowed},
		{"forbidden", status(http.StatusForbidden), allowed},
		{"failing", status(http.StatusInternalServerError), unknown},
		{"overloaded", status(http.StatusServiceUnavailable), unknown},
		{"no answer", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, unknown},
		{"cut off", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1000")
			disallowSecret(w, r)
		}, unknown},
		{"redirected", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery == "" {
				http.Redirect(w, r, "/robots.txt?moved", http.StatusFound)
				return
			}
			disallowSecret(w, r)
		}, disallowed},
		{"endless", func(w http.ResponseWriter, r *http.Request) {
			disallowSecret(w, r)
			for r.Context().Err() == nil {
				io.WriteString(w, strings.Repeat("# more\n", 1000))
			}
		}, disallowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, asked := robotsServer(t, tt.robots)
			f := NewFetcher(&FetcherOptions{ObeyRobots: true, Timeout: 10 * time.Second})
			resp, err := f.Fetch(srv.URL + "/secret")
			if err == nil {
				resp.Body.Close()
			}
			if (err == nil) != (tt.want == allowed) || errors.Is(err, uzerr.ErrRobotsDisallowed) != (tt.want == disallowed) {
				t.Errorf("err = %v", err)
			}
			if got := asked.Load() >= 100; got != (tt.want == allowed) {
				t.Errorf("page requested: %v", got)
			}
		})
	}
}

// The scripts of a page ask a failing server once, not one after the other.
func TestRobotsFailureIsKept(t *testing.T) {
	srv, asked := robotsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	f := NewFetcher(&FetcherOptions{ObeyRobots: true})
	start := time.Now()
	for range 3 {
		if _, err := f.Fetch(srv.URL + "/public?EOF"); err == nil || !strings.Contains(err.Error(), "robots.txt first: HTTP 503") { //nolint:bodyclose // fails
			t.Errorf("err = %v", err)
		}
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("robots.txt requested %d times, want 1", n)
	}
	if d := time.Since(start); d >= retryBaseDelay {
		t.Errorf("took %v, so the failure was tried again", d)
	}
}

// A Fetcher may live long, so an answer does not count forever.
func TestRobotsAnswerExpires(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	srv, asked := robotsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		if broken.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	f := NewFetcher(&FetcherOptions{ObeyRobots: true})
	robots, ok := f.client.Transport.(*robotsTransport)
	if !ok {
		t.Fatalf("transport = %T", f.client.Transport)
	}
	now := time.Now()
	robots.now = func() time.Time { return now }

	for _, step := range []struct {
		name      string
		later     time.Duration
		wantErr   bool
		wantAsked int32
	}{
		{"server fails", 0, true, 1},
		{"failure is kept", robotsFailureAge - time.Second, true, 1},
		{"failure expires", time.Second, false, 2},
		{"rules are kept", robotsMaxAge - time.Second, false, 2},
		{"rules expire", time.Second, false, 3},
	} {
		now = now.Add(step.later)
		resp, err := f.Fetch(srv.URL + "/public")
		if err == nil {
			resp.Body.Close()
		}
		if (err != nil) != step.wantErr || asked.Load() != step.wantAsked {
			t.Errorf("%s: err = %v, robots.txt requested %d times, want %d", step.name, err, asked.Load(), step.wantAsked)
		}
		broken.Store(false)
	}
}

// The name that is sent is the one that the rules are chosen by.
func TestRobotsUserAgent(t *testing.T) {
	var asked atomic.Value
	srv, _ := robotsServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.UserAgent())
		io.WriteString(w, "User-agent: TestBot\nDisallow: /public\n")
	})
	const agent = "TestBot/1.0"
	f := NewFetcher(&FetcherOptions{ObeyRobots: true, UserAgent: agent})
	if _, err := f.Fetch(srv.URL + "/public"); !errors.Is(err, uzerr.ErrRobotsDisallowed) { //nolint:bodyclose // fails
		t.Errorf("err = %v, want ErrRobotsDisallowed", err)
	}
	if got := asked.Load(); got != agent {
		t.Errorf("robots.txt requested by %q, want %q", got, agent)
	}
}

// The rules of one site say nothing about another, and a site that is slow to
// answer does not delay the others.
func TestRobotsPerSite(t *testing.T) {
	strict, _ := robotsServer(t, disallowSecret)
	open, _ := robotsServer(t, http.NotFound)
	reached := make(chan struct{})
	slow, _ := robotsServer(t, func(_ http.ResponseWriter, r *http.Request) {
		close(reached)
		<-r.Context().Done()
	})
	f := NewFetcher(&FetcherOptions{ObeyRobots: true})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	slowCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.FetchContext(slowCtx, slow.URL) //nolint:bodyclose,errcheck // given up
	}()
	defer func() { stop(); <-done }()
	select {
	case <-reached:
	case <-ctx.Done():
		t.Fatal("the slow site was not asked for its robots.txt")
	}

	if _, err := f.FetchContext(ctx, strict.URL+"/secret"); !errors.Is(err, uzerr.ErrRobotsDisallowed) { //nolint:bodyclose // fails
		t.Errorf("strict site: err = %v, want ErrRobotsDisallowed", err)
	}
	resp, err := f.FetchContext(ctx, open.URL+"/secret")
	if err != nil {
		t.Fatalf("open site: %v", err)
	}
	resp.Body.Close()

	// Whoever needs the slow site can still give up.
	short, cancelShort := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancelShort()
	if _, err := f.FetchContext(short, slow.URL); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil { //nolint:bodyclose // fails
		t.Errorf("slow site: err = %v, want DeadlineExceeded at once", err)
	}
}

// Obeying robots.txt does not lift the restriction to public addresses, neither
// for robots.txt nor for the request itself.
func TestRobotsPublicOnly(t *testing.T) {
	srv, asked := robotsServer(t, disallowSecret)
	f := NewFetcher(&FetcherOptions{ObeyRobots: true}).PublicOnly()
	if _, err := f.Fetch(srv.URL + "/public"); !errors.Is(err, uzerr.ErrPrivateAddress) { //nolint:bodyclose // fails
		t.Errorf("err = %v, want ErrPrivateAddress", err)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("%d requests reached the private address", n)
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
