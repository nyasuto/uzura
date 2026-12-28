package network

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSiteHeaders(t *testing.T) {
	tests := []struct {
		name, target, from string
		site, referer      string
	}{
		{"same origin", "https://a.test/x", "https://u:pw@a.test/p?t=1#frag", "same-origin", "https://a.test/p?t=1"},
		{"other site", "https://b.test/x", "https://u:pw@a.test/p?t=1", "cross-site", "https://a.test/"},
		{"other port", "https://a.test:8443/x", "https://a.test/p", "cross-site", "https://a.test/"},
		{"no longer encrypted", "http://b.test/x", "https://a.test/p", "cross-site", ""},
		{"no origin", "https://b.test/x", "about:blank", "cross-site", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := SiteHeaders(tt.target, tt.from)
			if got := h.Get("Sec-Fetch-Site"); got != tt.site {
				t.Errorf("Sec-Fetch-Site = %q, want %q", got, tt.site)
			}
			if got := h.Get("Referer"); got != tt.referer {
				t.Errorf("Referer = %q, want %q", got, tt.referer)
			}
		})
	}
}

// A redirect must not carry what the first request said to another site.
func TestRedirectSiteHeaders(t *testing.T) {
	var got http.Header
	show := func(_ http.ResponseWriter, r *http.Request) { got = r.Header }
	other := httptest.NewServer(http.HandlerFunc(show))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/show", show)
	mux.HandleFunc("/same", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/show", http.StatusFound) })
	mux.HandleFunc("/out", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	})
	site := httptest.NewServer(mux)
	defer site.Close()
	page := site.URL + "/page?token=SECRET"

	tests := []struct {
		name          string
		path          string
		from          string // "" if the caller opens the URL
		site, referer string
	}{
		{"link to the same site", "/same", page, "same-origin", page},
		{"link to another site", "/out", page, "cross-site", site.URL + "/"},
		{"opened by the caller", "/out?token=SECRET", "", "none", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var headers http.Header
			if tt.from != "" {
				headers = SiteHeaders(site.URL+tt.path, tt.from)
			}
			f := NewFetcher(nil)
			resp, err := f.FetchContextWithHeaders(context.Background(), site.URL+tt.path, headers)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if s := got.Get("Sec-Fetch-Site"); s != tt.site {
				t.Errorf("Sec-Fetch-Site = %q, want %q", s, tt.site)
			}
			if r := got.Get("Referer"); r != tt.referer {
				t.Errorf("Referer = %q, want %q", r, tt.referer)
			}
		})
	}
}

func TestResourceHintsDoNotLeakPageURL(t *testing.T) {
	var referer, site string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		referer, site = r.Header.Get("Referer"), r.Header.Get("Sec-Fetch-Site")
	}))
	defer other.Close()
	NewFetcher(nil).FetchResourceHints(context.Background(), "http://u:pw@a.test/p?token=SECRET", []string{other.URL + "/a.css"})
	if referer != "http://a.test/" || site != "cross-site" {
		t.Errorf("Referer = %q, Sec-Fetch-Site = %q", referer, site)
	}
	if strings.Contains(referer, "pw") {
		t.Error("the password was sent to another site")
	}
}
