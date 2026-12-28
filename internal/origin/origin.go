// Package origin compares where URLs belong, in the terms that browsers and
// servers use to keep sites apart.
package origin

import (
	"net/url"
	"strings"

	"golang.org/x/net/idna"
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
// only in how the host is written or in a default port have the same origin.
func Of(u *url.URL) string {
	if u.Host == "" {
		return "null"
	}
	host := asciiHost(u)
	if port := u.Port(); port != "" {
		host += ":" + port
	}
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
	host := asciiHost(u)
	if domain, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil && !isIP(host) {
		return domain
	}
	return host
}

// asciiHost returns the host without its port in the form that is used on the
// network, in which one name cannot be written in two ways.
func asciiHost(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	if ascii, err := idna.Lookup.ToASCII(host); err == nil {
		return ascii
	}
	return host
}

func isIP(host string) bool {
	return strings.HasPrefix(host, "[") || strings.Trim(host, "0123456789.") == ""
}
