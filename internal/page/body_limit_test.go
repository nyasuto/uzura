package page

import (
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

// A page over the size limit is refused, and the page that was open stays.
func TestNavigateRejectsHugeBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/huge" {
			io.CopyN(w, neverEnding('x'), network.MaxDocumentSize+1)
			return
		}
		io.WriteString(w, "<h1>small</h1>")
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
}

type neverEnding byte

func (b neverEnding) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}
