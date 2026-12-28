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
		{"same site", "https://a.example.com/x", "https://b.example.com/p", "same-site", "https://b.example.com/"},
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
func TestUpdateSiteHeaders(t *testing.T) {
	const page = "https://a.test/page?token=SECRET"
	tests := []struct {
		name, from            string // from is "" if the caller opens the URL
		hops                  []string
		site, referer, origin string
	}{
		{"same site", page, []string{"https://a.test/1", "https://A.test:443/2"}, "same-origin", page, "https://a.test"},
		{"to another site", page, []string{"https://a.test/1", "https://b.test/2"}, "cross-site", "https://a.test/", "https://a.test"},
		{"back from another site", page, []string{"https://b.test/1", "https://a.test/2"}, "cross-site", "https://a.test/", "null"},
		{"there and back", page, []string{"https://a.test/1", "https://b.test/2", "https://a.test/3"}, "cross-site", "https://a.test/", "null"},
		{"within the site", "https://a.example.com/", []string{"https://a.example.com/1", "https://www.example.com/2"},
			"same-site", "https://a.example.com/", "https://a.example.com"},
		{"out of the site", "https://a.example.com/", []string{"https://a.example.com/1", "https://www.example.com/2", "https://b.test/3"},
			"cross-site", "https://a.example.com/", "null"},
		{"opened by the caller", "", []string{"https://a.test/1?token=SECRET", "https://b.test/2"}, "none", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := func(url string) *http.Request {
				req, err := http.NewRequest(http.MethodPost, url, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				return req
			}
			req := request(tt.hops[0])
			first := http.Header{"Sec-Fetch-Site": {"none"}}
			if tt.from != "" {
				first = SiteHeaders(tt.hops[0], tt.from)
				first.Set("Origin", strings.TrimSuffix(tt.from[:strings.Index(tt.from[8:], "/")+8], "/"))
			}
			req.Header = first
			for _, hop := range tt.hops[1:] {
				next := request(hop)
				next.Header = first.Clone() // as net/http does
				updateSiteHeaders(next, req)
				req = next
			}
			for name, want := range map[string]string{"Sec-Fetch-Site": tt.site, "Referer": tt.referer, "Origin": tt.origin} {
				if got := req.Header.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

// Logins and payments end with a GET that comes back from another site.
func TestRedirectToGetHasNoOrigin(t *testing.T) {
	var got http.Header
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/done", http.StatusSeeOther) })
	mux.HandleFunc("/done", func(_ http.ResponseWriter, r *http.Request) { got = r.Header })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	resp, err := NewFetcher(nil).PostContext(context.Background(), srv.URL+"/login", nil, http.Header{"Origin": {srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if o, ok := got["Origin"]; ok {
		t.Errorf("Origin = %q", o)
	}
}

// The client applies updateSiteHeaders with the request before, not the first.
func TestRedirectSiteHeaders(t *testing.T) {
	var got http.Header
	var hops []string // URLs of the servers to redirect to, last one first
	handler := func(w http.ResponseWriter, r *http.Request) {
		got = r.Header
		if n := len(hops); n > 0 {
			next := hops[n-1]
			hops = hops[:n-1]
			http.Redirect(w, r, next, http.StatusTemporaryRedirect)
		}
	}
	a := httptest.NewServer(http.HandlerFunc(handler))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(handler))
	defer b.Close()
	other := strings.Replace(b.URL, "127.0.0.1", "localhost", 1)

	hops = []string{a.URL + "/3", other + "/2"}
	resp, err := NewFetcher(nil).FetchContextWithHeaders(context.Background(), a.URL+"/1", SiteHeaders(a.URL+"/1", a.URL+"/page?token=SECRET"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if site, ref := got.Get("Sec-Fetch-Site"), got.Get("Referer"); site != "cross-site" || ref != a.URL+"/" {
		t.Errorf("Sec-Fetch-Site = %q, Referer = %q", site, ref)
	}

	hops = []string{other + "/2"}
	resp, err = NewFetcher(nil).Fetch(a.URL + "/1?token=SECRET")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ref := got.Get("Referer"); ref != "" {
		t.Errorf("Referer = %q for a URL opened by the caller", ref)
	}
}

func TestResourceHintsDoNotLeakPageURL(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header }))
	defer srv.Close()
	f := NewFetcher(nil)

	f.FetchResourceHints(context.Background(), "http://u:pw@a.test/p?token=SECRET", []string{srv.URL + "/a.css"})
	if ref, site := got.Get("Referer"), got.Get("Sec-Fetch-Site"); ref != "http://a.test/" || site != "cross-site" {
		t.Errorf("style sheet: Referer = %q, Sec-Fetch-Site = %q", ref, site)
	}
	f.FetchFavicon(context.Background(), strings.Replace(srv.URL, "://", "://u:pw@", 1)+"/p")
	if ref, site := got.Get("Referer"), got.Get("Sec-Fetch-Site"); ref != srv.URL+"/p" || site != "same-origin" {
		t.Errorf("favicon: Referer = %q, Sec-Fetch-Site = %q", ref, site)
	}
}
