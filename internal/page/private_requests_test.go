package page

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
)

// pathLog is a server that records the requests it gets.
type pathLog struct {
	*httptest.Server
	mu   sync.Mutex
	hits []string
}

func newPathLog(t *testing.T, h http.HandlerFunc) *pathLog {
	t.Helper()
	l := &pathLog{}
	l.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.hits = append(l.hits, r.Method+r.URL.RequestURI())
		l.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(l.Close)
	return l
}

func (l *pathLog) requests() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.hits)
}

// privateFetcher treats only the address of srv as private.
func privateFetcher(srv *httptest.Server) *network.Fetcher {
	addr := netip.MustParseAddrPort(srv.Listener.Addr().String())
	return network.NewFetcher(&network.FetcherOptions{IsPrivate: func(ap netip.AddrPort) bool { return ap == addr }})
}

// Favicons and style sheets are requested without scripts, too.
func TestResourceHintsOfPublicPageCannotReachLAN(t *testing.T) {
	lan := newPathLog(t, func(http.ResponseWriter, *http.Request) {})
	public := newPathLog(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			http.Redirect(w, r, lan.URL+"/reboot?yes=1", http.StatusFound)
		}
	})
	p := New(&Options{Fetcher: privateFetcher(lan.Server)})
	defer p.Close()
	urls := []string{lan.URL + "/a.css", "/b.css"}

	p.sendResourceHints(context.Background(), &document{url: public.URL + "/"}, urls)
	if hits := lan.requests(); len(hits) > 0 {
		t.Errorf("private server got %v", hits)
	}
	if hits := public.requests(); !slices.Equal(hits, []string{"GET/favicon.ico", "HEAD/b.css"}) {
		t.Errorf("public server got %v", hits)
	}

	p.sendResourceHints(context.Background(), &document{url: lan.URL + "/", private: true}, urls)
	if hits := lan.requests(); !slices.Equal(hits, []string{"GET/favicon.ico", "HEAD/a.css", "HEAD/b.css"}) {
		t.Errorf("private server got %v for its own page", hits)
	}
}

// A second visit to the same URL can lead somewhere else.
func TestReloadByScriptCannotReachLAN(t *testing.T) {
	lan := newPathLog(t, func(http.ResponseWriter, *http.Request) {})
	var visits int
	public := newPathLog(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			return
		}
		visits++
		if visits > 1 {
			http.Redirect(w, r, lan.URL, http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`<script>location.reload()</script>`))
	})
	p := New(&Options{Fetcher: privateFetcher(lan.Server), EnableScripts: true})
	defer p.Close()
	if err := p.Navigate(context.Background(), public.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if hits := lan.requests(); visits != 2 || len(hits) > 0 {
		t.Errorf("%d visits, private server got %v", visits, hits)
	}
}

// An interceptor lifts the restriction by choosing another URL, not by letting
// the request go on as it is.
func TestInterceptedScriptAndLAN(t *testing.T) {
	lan := newPathLog(t, func(http.ResponseWriter, *http.Request) {})
	public := newPathLog(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte(`<script src="` + lan.URL + `/lib.js"></script><script src="/local.js"></script>`))
		}
	})
	p := New(&Options{
		Fetcher: privateFetcher(lan.Server), EnableScripts: true,
		RequestInterceptor: func(_ context.Context, req InterceptedRequest) (*InterceptResult, error) {
			if req.URL == public.URL+"/local.js" {
				return &InterceptResult{Action: InterceptContinue, URL: lan.URL + "/chosen.js"}, nil
			}
			return &InterceptResult{Action: InterceptContinue, URL: req.URL}, nil
		},
	})
	defer p.Close()
	if err := p.Navigate(context.Background(), public.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if hits := lan.requests(); !slices.Equal(hits, []string{"GET/chosen.js"}) {
		t.Errorf("private server got %v", hits)
	}
}

// A navigation that does not say who asked for it is restricted, with and
// without scripts.
func TestUnmarkedNavigationCannotReachLAN(t *testing.T) {
	for _, scripts := range []bool{false, true} {
		lan := newPathLog(t, func(http.ResponseWriter, *http.Request) {})
		public := newPathLog(t, func(http.ResponseWriter, *http.Request) {})
		p := New(&Options{Fetcher: privateFetcher(lan.Server), EnableScripts: scripts})
		t.Cleanup(func() { p.Close() })
		if err := p.Navigate(context.Background(), public.URL+"/"); err != nil {
			t.Fatal(err)
		}
		moved, err := p.navigate(context.Background(), &js.Navigation{Method: http.MethodGet, URL: lan.URL + "/x"}, p.URL())
		if hits := lan.requests(); moved || err != nil || len(hits) > 0 {
			t.Errorf("scripts %v: moved = %v, err = %v, private server got %v", scripts, moved, err, hits)
		}
	}
}

func TestClosingPageStopsResourceHints(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	srv := newPathLog(t, func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			close(started)
			<-r.Context().Done()
			close(stopped)
		}
	})
	p := New(nil)
	if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	<-started
	p.Close()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Error("the favicon request outlived the page")
	}
}
