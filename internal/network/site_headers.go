package network

import (
	"net/http"
	"net/url"
)

const (
	siteSame  = "same-origin"
	siteCross = "cross-site"
)

// SiteHeaders returns the headers that tell the server of target that the page
// at from makes the request. Servers use them to reject forged cross-site
// requests, so they must be truthful.
func SiteHeaders(target, from string) http.Header {
	h := http.Header{"Sec-Fetch-Site": {siteCross}}
	t, err := url.Parse(target)
	if err != nil {
		return h
	}
	f, err := url.Parse(from)
	if err != nil {
		return h
	}
	if sameOrigin(t, f) {
		h.Set("Sec-Fetch-Site", siteSame)
	}
	if ref := referer(t, f); ref != "" {
		h.Set("Referer", ref)
	}
	return h
}

// updateSiteHeaders corrects the headers of SiteHeaders in next, the request
// that follows a redirect answering prev. net/http copies them from the first
// request, or, without a Referer, sends the redirecting URL, which can contain
// secrets. A browser does not name the redirecting URL at all.
func updateSiteHeaders(next, prev *http.Request) {
	next.Header.Del("Referer")
	if from, err := url.Parse(prev.Header.Get("Referer")); err == nil {
		if ref := referer(next.URL, from); ref != "" {
			next.Header.Set("Referer", ref)
		}
	}
	// Once a request has crossed sites it stays that way, even if it returns.
	site := prev.Header.Get("Sec-Fetch-Site")
	if site == siteSame && !sameOrigin(next.URL, prev.URL) {
		site = siteCross
	}
	if site != "" {
		next.Header.Set("Sec-Fetch-Site", site)
	}
}

// referer returns what a request to target may reveal about the page at from,
// or "" for nothing. This is the default policy of browsers,
// strict-origin-when-cross-origin.
func referer(target, from *url.URL) string {
	if from.Host == "" || (from.Scheme != "http" && from.Scheme != "https") {
		return ""
	}
	if sameOrigin(target, from) {
		u := *from
		u.Fragment, u.RawFragment, u.User = "", "", nil
		return u.String()
	}
	if from.Scheme == "https" && target.Scheme != "https" {
		return ""
	}
	return from.Scheme + "://" + from.Host + "/"
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && a.Host == b.Host
}
