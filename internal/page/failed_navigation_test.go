package page

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
)

// The scripts of a page can lead nowhere. The request that led to the page was
// answered all the same, so it must not look as if it had to be repeated.
func TestScriptsLeadNowhere(t *testing.T) {
	tests := []struct {
		name, script, to, reason string
	}{
		{"dead server", `location.href = "http://127.0.0.1:1/"`, "http://127.0.0.1:1/", "connection refused"},
		{"loop", `location.reload()`, "/order", "too many redirects"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var orders atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" {
					fmt.Fprint(w, `<form method="post" action="/order"><button id="go">buy</button></form>`)
					return
				}
				if r.Method == http.MethodPost {
					orders.Add(1)
				}
				fmt.Fprintf(w, `<title>ordered</title><script>%s</script>`, tt.script)
			}))
			defer srv.Close()
			p := open(t, srv.URL+"/")
			moved, err := p.Click(context.Background(), find(t, p, "#go"))
			if !moved || err != nil || orders.Load() != 1 {
				t.Errorf("moved = %v, err = %v, %d orders", moved, err, orders.Load())
			}
			if p.URL() != srv.URL+"/order" || p.Document().Title() != "ordered" {
				t.Errorf("at %s %q", p.URL(), p.Document().Title())
			}
			if err := p.StrandedBy(); err == nil || err.URL != tt.to && err.URL != srv.URL+tt.to || !strings.Contains(err.Reason(), tt.reason) {
				t.Errorf("StrandedBy = %v", err)
			}
			if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil || p.StrandedBy() != nil {
				t.Errorf("next page: err = %v, StrandedBy = %v", err, p.StrandedBy())
			}
		})
	}
}

// An action that ran out of time must not submit its form with the next one.
func TestInterruptedActionDoesNotNavigateLater(t *testing.T) {
	const loop = `for (;;) {}`
	for name, handler := range map[string]string{
		"button": loop,
		"timer":  `setTimeout(function() { document.forms[0].submit() }, 0); ` + loop,
		// By then the page has ticked during the action.
		"timer behind timer": `e.preventDefault(); setTimeout(function() { ` + loop + ` }, 50); setTimeout(function() { document.forms[0].submit() }, 51)`,
	} {
		t.Run(name, func(t *testing.T) {
			var posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
				}
				fmt.Fprintf(w, `<body><form method="post" action="/buy"><input id="q"><button id="go">buy</button></form>
					<script>setTimeout(function() { document.title = "from the page" }, 1050)
					var ticks = 0; (function tick() { ticks++; setTimeout(tick, 20) })()
					document.getElementById("go").addEventListener("click", function(e) { %s })</script>`, handler)
			}))
			defer srv.Close()
			p := open(t, srv.URL+"/")
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if _, err := p.Click(ctx, find(t, p, "#go")); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want DeadlineExceeded", err)
			}
			if moved, err := p.Fill(context.Background(), find(t, p, "#q"), "x"); moved || err != nil || posts.Load() != 0 {
				t.Errorf("moved = %v, err = %v, %d posts", moved, err, posts.Load())
			}
			if before, _ := p.VM().Eval(`ticks`); true {
				_, err := p.Run(context.Background(), 100*time.Millisecond, func(*js.VM) error { return nil })
				if after, _ := p.VM().Eval(`ticks`); err != nil || after == before {
					t.Errorf("the page stopped ticking at %v (%v)", before, err)
				}
			}
			if got := p.Document().Title(); got != "from the page" {
				t.Errorf("title = %q: the timers of the page itself are to go on", got)
			}
		})
	}
}

// Closing the page is not a failure of its scripts.
func TestCloseWhileScriptsNavigate(t *testing.T) {
	waiting := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(waiting)
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, `<script>location.href = "/slow"</script>`)
	}))
	defer srv.Close()
	p := newPage()
	go func() {
		<-waiting
		p.Close()
	}()
	if err := p.Navigate(context.Background(), srv.URL+"/"); !errors.Is(err, ErrPageClosed) {
		t.Errorf("err = %v, want ErrPageClosed", err)
	}
}

// A script that is kept from navigating does not concern later actions.
func TestStrandedByIsAboutTheLastAction(t *testing.T) {
	l := newLANTest(t, `<button id="later" onclick="setTimeout(function() { location.href = 'LAN/x' }, 5)">x</button><b id="b">x</b>`)
	p, _ := l.open(t, l.public+"/", true)
	for _, step := range [][2]string{{"#later", l.lan + "/x"}, {"#b", ""}} {
		sel, stranded := step[0], step[1]
		if _, err := p.Click(context.Background(), find(t, p, sel)); err != nil {
			t.Fatal(err)
		}
		if err := p.StrandedBy(); (err != nil) != (stranded != "") || err != nil && err.URL != stranded {
			t.Errorf("after clicking %s: StrandedBy = %v", sel, err)
		}
	}
}

// Every request that starts also ends for the observer.
func TestFailedLoadIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			w.Header().Set("Content-Encoding", "gzip")
			fmt.Fprint(w, "not gzip")
			return
		}
		_, _ = w.Write(bytes.Repeat([]byte("a"), network.MaxDocumentSize+1))
	}))
	defer srv.Close()
	for _, path := range []string{"/broken", "/large"} {
		var events []NetworkEventType
		p := New(&Options{NetworkObserver: func(e NetworkEvent) { events = append(events, e.Type) }})
		if err := p.Navigate(context.Background(), srv.URL+path); err == nil {
			t.Errorf("%s: no error", path)
		}
		p.Close()
		if !slices.Equal(events, []NetworkEventType{NetworkRequestWillBeSent, NetworkLoadingFailed}) {
			t.Errorf("%s: events = %v", path, events)
		}
	}
}

// Changing the response of a local server does not make its page a public one.
func TestFulfilledResponseOfLANPageCanReachLAN(t *testing.T) {
	l := newLANTest(t, "")
	for _, tt := range []struct {
		stage InterceptStage
		want  string
	}{
		{StageResponse, "lib"},
		{StageRequest, "mock"}, // no server is involved, so nothing says it is local
	} {
		p := New(&Options{
			Fetcher: l.fetcher, EnableScripts: true,
			RequestInterceptor: func(_ context.Context, req InterceptedRequest) (*InterceptResult, error) {
				if req.Stage != tt.stage || req.URL != l.lan+"/" {
					return nil, nil
				}
				return &InterceptResult{Action: InterceptFulfill, ResponseBody: []byte(`<title>mock</title><script src="/lib.js"></script>`)}, nil
			},
		})
		if err := p.Navigate(context.Background(), l.lan+"/"); err != nil {
			t.Fatal(err)
		}
		if got := p.Document().Title(); got != tt.want {
			t.Errorf("stage %v: title = %q, want %q", tt.stage, got, tt.want)
		}
		p.Close()
	}
}

// The observer sees what a client of the protocol expects, also if an
// interceptor changes the course of events.
func TestInterceptedLoadIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	load := func(change func(InterceptedRequest) *InterceptResult) (p *Page, last NetworkEvent) {
		p = New(&Options{
			NetworkObserver: func(e NetworkEvent) {
				if e.Type != NetworkLoadingFinished {
					last = e
				}
			},
			RequestInterceptor: func(_ context.Context, req InterceptedRequest) (*InterceptResult, error) { return change(req), nil },
		})
		t.Cleanup(func() { p.Close() })
		_ = p.Navigate(context.Background(), srv.URL+"/a")
		return p, last
	}

	if _, e := load(func(InterceptedRequest) *InterceptResult {
		return &InterceptResult{Action: InterceptFail, ErrorReason: "AccessDenied"}
	}); e.Type != NetworkLoadingFailed || e.ErrorText != "AccessDenied" {
		t.Errorf("blocked: %+v", e)
	}
	if p, e := load(func(req InterceptedRequest) *InterceptResult {
		if req.Stage == StageRequest {
			return &InterceptResult{Action: InterceptContinue, URL: srv.URL + "/b"}
		}
		return nil
	}); e.Type != NetworkResponseReceived || e.URL != srv.URL+"/b" || p.URL() != srv.URL+"/a" {
		t.Errorf("sent elsewhere: %+v, page at %s", e, p.URL())
	}
	if p, e := load(func(req InterceptedRequest) *InterceptResult {
		if req.Stage == StageResponse {
			return &InterceptResult{Action: InterceptContinue, RespStatusCode: 418, RespHeaders: map[string]string{"X-A": "1"}}
		}
		return nil
	}); e.StatusCode != 418 || p.ResponseStatusCode() != 418 || p.ResponseHeaders().Get("X-A") != "1" {
		t.Errorf("response changed: %+v, page has %d %v", e, p.ResponseStatusCode(), p.ResponseHeaders())
	}
}

// Scripts beyond the limit still run, but are not all held at the same time.
func TestPrefetchIsLimited(t *testing.T) {
	const scripts, size, limit = 40, 1000, 5000
	defer func(old int64) { maxPrefetched = old }(maxPrefetched)
	maxPrefetched = limit

	var early atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<script src="/first.js"></script>`)
			for i := range scripts {
				fmt.Fprintf(w, `<script src="/%d.js"></script>`, i)
			}
			fmt.Fprint(w, `<script>document.title = n</script>`)
		case "/first.js":
			// Wait until no other script is requested any more.
			for before := int32(-1); early.Load() != before; time.Sleep(200 * time.Millisecond) {
				before = early.Load()
			}
			if n := early.Load(); n > limit/size+maxScriptFetches {
				t.Errorf("%d scripts were waiting", n)
			}
			fmt.Fprint(w, "var n = 0")
		default:
			early.Add(1)
			fmt.Fprintf(w, "n++; /*%s*/", strings.Repeat("a", size))
		}
	}))
	defer srv.Close()
	p := open(t, srv.URL+"/")
	if got := p.Document().Title(); got != fmt.Sprint(scripts) {
		t.Errorf("%s scripts ran, want %d", got, scripts)
	}
}
