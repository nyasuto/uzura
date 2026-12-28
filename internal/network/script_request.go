package network

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

// ScriptRequest is a request made by a script of a page (fetch or
// XMLHttpRequest), as opposed to one the caller asked for.
type ScriptRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
	// AllowPrivate lets the request reach addresses that are not public. Set it
	// only if the page itself comes from such an address.
	AllowPrivate bool
	// SendCookies reports whether cookies are used for a URL. It is asked again
	// for every redirect.
	SendCookies func(*url.URL) bool
}

// DoScriptRequest sends a request on behalf of a page script. It does not
// retry. The caller must close the response body.
func (f *Fetcher) DoScriptRequest(ctx context.Context, r *ScriptRequest) (*http.Response, error) {
	client := *f.client
	if !r.AllowPrivate {
		client.Transport = f.publicTransport()
	}
	if client.Jar != nil {
		client.Jar = filteredJar{jar: client.Jar, allowed: r.SendCookies}
	}

	var body io.Reader = http.NoBody
	if len(r.Body) > 0 {
		body = bytes.NewReader(r.Body)
	}
	h := http.Header{
		"Accept":         {"*/*"},
		"Sec-Fetch-Dest": {"empty"},
		"Sec-Fetch-Mode": {"cors"},
	}
	for k, v := range r.Header {
		h[k] = v
	}
	req, err := f.newRequest(ctx, r.Method, r.URL, body, h)
	if err != nil {
		return nil, err
	}
	// These describe a navigation started by the user.
	req.Header.Del("Sec-Fetch-User")
	req.Header.Del("Upgrade-Insecure-Requests")
	return client.Do(req)
}

// filteredJar hides the cookies of the URLs that are not allowed.
type filteredJar struct {
	jar     http.CookieJar
	allowed func(*url.URL) bool
}

func (j filteredJar) Cookies(u *url.URL) []*http.Cookie {
	if j.allowed == nil || !j.allowed(u) {
		return nil
	}
	return j.jar.Cookies(u)
}

func (j filteredJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if j.allowed != nil && j.allowed(u) {
		j.jar.SetCookies(u, cookies)
	}
}

// publicTransport returns the transport that connects to public addresses
// only. The address is checked when the connection is made, so neither a
// redirect nor a changing DNS answer gets around it. Its connections are not
// shared with the transport for navigations, which may go anywhere.
func (f *Fetcher) publicTransport() http.RoundTripper {
	f.publicOnce.Do(func() {
		f.public = newTransport(func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("checking address %q: %w", address, err)
			}
			if IsPrivateAddr(ap.Addr()) {
				return fmt.Errorf("%w: %s", uzerr.ErrPrivateAddress, ap.Addr())
			}
			return nil
		})
	})
	return f.public
}

// Address ranges that netip does not classify as private but that do not lead
// to the public internet either.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // shared address space, also used by VPNs
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // IPv4 behind NAT64
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"), // IPv4 in 6to4
}

// IsPrivateAddr reports whether addr is not on the public internet: this
// machine, the local network, or the metadata service of a cloud provider.
func IsPrivateAddr(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return true
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// IsPrivateHostPort is IsPrivateAddr for the address of a connection.
func IsPrivateHostPort(addr net.Addr) bool {
	ap, err := netip.ParseAddrPort(addr.String())
	return err == nil && IsPrivateAddr(ap.Addr())
}
