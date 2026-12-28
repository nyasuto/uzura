package network

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

func TestLimitBody(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		limit   int64
		want    string
		wantErr bool
	}{
		{"empty", "", 4, "", false},
		{"under", "abc", 4, "abc", false},
		{"exact", "abcd", 4, "abcd", false},
		{"one over", "abcde", 4, "abcd", true},
		{"far over", strings.Repeat("x", 5000), 4, "xxxx", true},
	}
	for _, tt := range tests {
		for name, src := range map[string]io.Reader{
			"whole":       strings.NewReader(tt.body),
			"byte a time": iotest.OneByteReader(strings.NewReader(tt.body)),
			"data+EOF":    iotest.DataErrReader(strings.NewReader(tt.body)),
		} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				got, err := io.ReadAll(limitBody(src, tt.limit))
				if string(got) != tt.want {
					t.Errorf("read %q, want %q", got, tt.want)
				}
				if errors.Is(err, uzerr.ErrBodyTooLarge) != tt.wantErr {
					t.Errorf("err = %v, want too large: %v", err, tt.wantErr)
				}
			})
		}
	}
}

// The rest of a discarded answer is not read, however long it is.
func TestRetryDropsEndlessBody(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 1 {
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		for r.Context().Err() == nil {
			io.WriteString(w, strings.Repeat("x", 4096))
		}
	}))
	defer srv.Close()

	const timeout = 10 * time.Second // ends the reading of the first answer if nothing else does
	start := time.Now()
	resp, err := NewFetcher(&FetcherOptions{Timeout: timeout}).Fetch(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if n := calls.Load(); resp.StatusCode != http.StatusOK || n != 2 {
		t.Errorf("status %d after %d requests, want 200 after 2", resp.StatusCode, n)
	}
	if d := time.Since(start); d > timeout/2 {
		t.Errorf("took %v, so the first answer was read until the timeout", d)
	}
}
