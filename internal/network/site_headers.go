package network

import (
	"net/http"
	"net/url"

	"github.com/nyasuto/uzura/internal/origin"
)

// SiteHeaders returns the headers that tell the server of target that the page
// at from makes the request. Servers use them to reject forged cross-site
// requests, so they must be truthful.
func SiteHeaders(target, from string) http.Header {
	h := http.Header{"Sec-Fetch-Site": {string(origin.CrossSite)}}
	t, err := url.Parse(target)
	if err != nil {
		return h
	}
	f, err := url.Parse(from)
	if err != nil {
		return h
	}
	h.Set("Sec-Fetch-Site", string(origin.Compare(t, f)))
	if ref := referer(t, f); ref != "" {
		h.Set("Referer", ref)
	}
	return h
}

// updateSiteHeaders corrects the headers that name the sender in next, the
// request that follows a redirect answering prev. net/http copies them from the
// first request, or, without a Referer, sends the redirecting URL, which can
// contain secrets. A browser does not name the redirecting URL at all.
func updateSiteHeaders(next, prev *http.Request) {
	next.Header.Del("Referer")
	if from, err := url.Parse(prev.Header.Get("Referer")); err == nil {
		if ref := referer(next.URL, from); ref != "" {
			next.Header.Set("Referer", ref)
		}
	}

	step := origin.Compare(next.URL, prev.URL)
	was := prev.Header.Get("Sec-Fetch-Site")
	if was != "" {
		next.Header.Set("Sec-Fetch-Site", string(moreDistant(origin.Relation(was), step)))
	}
	// A request that another site sends on is no longer that of its origin.
	if o := prev.Header.Get("Origin"); o != "" {
		if was != string(origin.SameOrigin) && step != origin.SameOrigin {
			o = "null"
		}
		next.Header.Set("Origin", o)
	}
	if next.Method == http.MethodGet || next.Method == http.MethodHead {
		next.Header.Del("Origin") // only the POST before the redirect had one
	}
}

// moreDistant combines the relations of two steps: a request that has left its
// origin or site stays that way, even if it returns. Values that are no
// relation, such as "none" for a request of the user, stay as they are.
func moreDistant(was, step origin.Relation) origin.Relation {
	switch was {
	case origin.SameOrigin:
		return step
	case origin.SameSite:
		if step == origin.CrossSite {
			return step
		}
	}
	return was
}

// referer returns what a request to target may reveal about the page at from,
// or "" for nothing. This is the default policy of browsers,
// strict-origin-when-cross-origin.
func referer(target, from *url.URL) string {
	if from.Host == "" || (from.Scheme != "http" && from.Scheme != "https") {
		return ""
	}
	if origin.Compare(target, from) == origin.SameOrigin {
		u := *from
		u.Fragment, u.RawFragment, u.User = "", "", nil
		return u.String()
	}
	if from.Scheme == "https" && target.Scheme != "https" {
		return ""
	}
	return origin.Of(from) + "/"
}
