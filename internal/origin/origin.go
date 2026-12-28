// Package origin compares where URLs belong, in the terms that browsers and
// servers use to keep sites apart.
package origin

import (
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Relation says how close two URLs are. The values are those of the
// Sec-Fetch-Site header.
type Relation string

// The relations, from the closest to the most distant.
const (
	SameOrigin Relation = "same-origin"
	SameSite   Relation = "same-site"
	CrossSite  Relation = "cross-site"
)

// Of returns the origin of a URL, or "null" if it has none. URLs that differ
// only in the case of the host or in a default port have the same origin.
func Of(u *url.URL) string {
	if u.Host == "" {
		return "null"
	}
	host := strings.ToLower(u.Host)
	switch u.Scheme {
	case "http":
		host = strings.TrimSuffix(host, ":80")
	case "https":
		host = strings.TrimSuffix(host, ":443")
	}
	return u.Scheme + "://" + host
}

// Compare returns the relation between two URLs.
func Compare(a, b *url.URL) Relation {
	switch {
	case a.Host == "" || b.Host == "" || a.Scheme != b.Scheme:
		return CrossSite
	case Of(a) == Of(b):
		return SameOrigin
	case site(a) == site(b):
		return SameSite
	}
	return CrossSite
}

// site returns the registrable domain of a URL, such as example.co.uk, or the
// whole host if there is none, as with an IP address.
func site(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if domain, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil && !isIP(host) {
		return domain
	}
	return host
}

func isIP(host string) bool {
	return strings.Contains(host, ":") || strings.Trim(host, "0123456789.") == ""
}
