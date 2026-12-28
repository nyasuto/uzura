package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

func TestPostContextIsNeverRetried(t *testing.T) {
	tests := []struct {
		name    string
		respond http.HandlerFunc
		wantErr bool
	}{
		{"503", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }, false},
		{"connection lost", func(w http.ResponseWriter, _ *http.Request) {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				hits.Add(1)
				tt.respond(w, r)
			}))
			defer srv.Close()

			resp, err := NewFetcher(nil).PostContext(context.Background(), srv.URL, []byte("a=1"), nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if resp != nil {
				resp.Body.Close()
			}
			if got := hits.Load(); got != 1 {
				t.Errorf("server received %d requests, want 1", got)
			}
		})
	}
}

func TestRedirectLimitIsPerRequest(t *testing.T) {
	var loops atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/once":
			http.Redirect(w, r, "/done", http.StatusFound)
		case "/loop":
			loops.Add(1)
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	defer srv.Close()

	f := NewFetcher(nil)
	for i := 0; i < MaxRedirects*2; i++ {
		resp, err := f.Fetch(srv.URL + "/once")
		if err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
		resp.Body.Close()
	}
	if _, err := f.Fetch(srv.URL + "/loop"); !errors.Is(err, uzerr.ErrTooManyRedirects) {
		t.Errorf("endless redirect: err = %v, want ErrTooManyRedirects", err)
	}
	if got := loops.Load(); got != MaxRedirects+1 {
		t.Errorf("followed the loop %d times, want %d", got, MaxRedirects+1)
	}
}

func TestFetchScript(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.js":
			io.WriteString(w, "var 店 = 1;")
		case "/big.js":
			io.WriteString(w, strings.Repeat("a", MaxScriptSize+1))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := NewFetcher(nil)
	if resp, src, err := f.FetchScript(context.Background(), srv.URL+"/ok.js", nil); err != nil || resp.StatusCode != 200 || string(src) != "var 店 = 1;" {
		t.Errorf("FetchScript = %q, %v", src, err)
	}
	if resp, _, err := f.FetchScript(context.Background(), srv.URL+"/missing.js", nil); err != nil || resp.StatusCode != 404 {
		t.Errorf("missing.js: %+v, %v", resp, err)
	}
	if _, _, err := f.FetchScript(context.Background(), srv.URL+"/big.js", nil); err == nil {
		t.Error("big.js: want an error")
	}
}
