package page

import (
	"bytes"
	"compress/gzip"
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

	uzerr "github.com/nyasuto/uzura/internal/errors"
	"github.com/nyasuto/uzura/internal/network"
)

// The scripts of a page can lead nowhere. The request that led to the page was
// answered all the same, so it must not look as if it had to be repeated.
func TestScriptsLeadNowhere(t *testing.T) {
	tests := []struct {
		name, script string
		want         error // nil for any
	}{
		{"dead server", `location.href = "http://127.0.0.1:1/"`, nil},
		{"loop", `location.reload()`, uzerr.ErrTooManyRedirects},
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
			if err := p.StrandedBy(); err == nil || tt.want != nil && !errors.Is(err, tt.want) {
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
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		fmt.Fprint(w, `<body><form method="post" action="/buy"><input id="q"><button id="go">buy</button></form>
			<script>document.getElementById("go").addEventListener("click", function() { for (;;) {} })</script>`)
	}))
	defer srv.Close()
	p := open(t, srv.URL+"/")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := p.Click(ctx, find(t, p, "#go")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if moved, err := p.Fill(context.Background(), find(t, p, "#q"), "x"); moved || err != nil || posts.Load() != 0 {
		t.Errorf("moved = %v, err = %v, %d posts", moved, err, posts.Load())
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

// Scripts beyond the limit still run, but are not all held at the same time.
func TestPrefetchIsLimited(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	fmt.Fprintf(gz, "n++; /*%s*/", strings.Repeat("a", 5<<20))
	gz.Close()
	const scripts = 20
	var early atomic.Int32
	slow := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			fmt.Fprint(w, `<script src="/slow.js"></script>`)
			for i := range scripts {
				fmt.Fprintf(w, `<script src="/s%d.js"></script>`, i)
			}
			fmt.Fprint(w, `<script>document.title = n</script>`)
		case r.URL.Path == "/slow.js":
			select { // long enough for the others to be downloaded, if they were
			case <-time.After(700 * time.Millisecond):
			case <-r.Context().Done():
			}
			close(slow)
			fmt.Fprint(w, "var n = 0")
		case strings.HasPrefix(r.URL.Path, "/s"):
			select {
			case <-slow:
			default:
				early.Add(1)
			}
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(buf.Bytes())
		}
	}))
	defer srv.Close()
	p := open(t, srv.URL+"/")
	if got := p.Document().Title(); got != fmt.Sprint(scripts) {
		t.Errorf("%s scripts ran, want %d", got, scripts)
	}
	if n := early.Load(); n*5<<20 > maxPrefetched+maxScriptFetches*5<<20 {
		t.Errorf("%d scripts were waiting", n)
	}
}
