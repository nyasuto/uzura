package page

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	uzerr "github.com/nyasuto/uzura/internal/errors"
	"github.com/nyasuto/uzura/internal/network"
)

// A page over the size limit is refused, and the page that was open stays. The
// limit counts what is left after decompression, because a small compressed
// answer can expand without bound.
func TestNavigateRejectsHugeBody(t *testing.T) {
	tests := []struct {
		name, contentType, encoding string
	}{
		{"UTF-8", "text/html; charset=utf-8", ""},
		{"no charset", "text/html", ""},
		{"converted", "text/html; charset=Shift_JIS", ""},
		{"unknown charset", "text/html; charset=x-unknown", ""},
		{"compressed", "text/html; charset=utf-8", "gzip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/huge" {
					w.Header().Set("Content-Type", "text/html")
					io.WriteString(w, "<h1>small</h1>")
					return
				}
				w.Header().Set("Content-Type", tt.contentType)
				body := io.Writer(w)
				if tt.encoding == "gzip" {
					w.Header().Set("Content-Encoding", "gzip")
					gz := gzip.NewWriter(w)
					defer gz.Close()
					body = gz
				}
				io.CopyN(body, neverEnding('x'), network.MaxDocumentSize+1)
			}))
			defer srv.Close()

			p := New(nil)
			defer p.Close()
			if err := p.Navigate(context.Background(), srv.URL+"/"); err != nil {
				t.Fatal(err)
			}
			err := p.Navigate(context.Background(), srv.URL+"/huge")
			if !errors.Is(err, uzerr.ErrBodyTooLarge) {
				t.Errorf("err = %v, want ErrBodyTooLarge", err)
			}
			if text := p.Document().DocumentElement().TextContent(); !strings.Contains(text, "small") {
				t.Errorf("open page = %.40q, want the previous one", text)
			}
		})
	}
}

type neverEnding byte

func (b neverEnding) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}
