package network

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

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

// A small compressed response must not expand past the limit.
func TestLoadDocumentRejectsHugeBody(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	for range MaxDocumentSize/len(chunk) + 1 {
		gz.Write(chunk)
	}
	gz.Close()

	for _, contentType := range []string{"text/html", "text/html; charset=utf-8", "text/html; charset=Shift_JIS"} {
		t.Run(contentType, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", contentType)
				w.Header().Set("Content-Encoding", "gzip")
				w.Write(buf.Bytes())
			}))
			defer srv.Close()

			_, err := NewFetcher(nil).LoadDocument(srv.URL)
			if !errors.Is(err, uzerr.ErrBodyTooLarge) {
				t.Errorf("err = %v, want ErrBodyTooLarge", err)
			}
		})
	}
}
