package page_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nyasuto/uzura/internal/page"
)

func TestCloseCancelsNavigation(t *testing.T) {
	started := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer ts.Close()

	p := page.New(nil)
	navErr := make(chan error, 1)
	go func() { navErr <- p.Navigate(context.Background(), ts.URL) }()
	<-started
	_ = p.Close()

	select {
	case err := <-navErr:
		if !errors.Is(err, page.ErrPageClosed) {
			t.Errorf("Navigate error = %v, want ErrPageClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Navigate did not return after Close")
	}
}

func TestCloseReleasesPage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<title>x</title><script>var x = 1;</script>")
	}))
	defer ts.Close()

	p := page.New(&page.Options{EnableScripts: true})
	if err := p.Navigate(context.Background(), ts.URL); err != nil {
		t.Fatal(err)
	}
	for range 2 { // closing again is fine
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if !p.IsClosed() || p.Document() != nil || p.URL() != "" {
		t.Errorf("closed = %v, document = %v, URL = %q", p.IsClosed(), p.Document(), p.URL())
	}
	if err := p.Navigate(context.Background(), ts.URL); !errors.Is(err, page.ErrPageClosed) {
		t.Errorf("Navigate after Close: %v, want ErrPageClosed", err)
	}
}
