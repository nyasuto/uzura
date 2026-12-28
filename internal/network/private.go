package network

import (
	"context"
	"fmt"
	"net/http/httptrace"
	"net/netip"
	"sync/atomic"
	"syscall"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

// Address ranges that netip does not classify as private but that do not lead
// to the public internet either.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // shared address space, also used by VPNs
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 for local use
	netip.MustParsePrefix("fec0::/10"),
}

var (
	nat64Prefix  = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourNet = netip.MustParsePrefix("2002::/16")
)

// IsPrivateAddr reports whether addr is not on the public internet: this
// machine, the local network, or the metadata service of a cloud provider.
func IsPrivateAddr(addr netip.Addr) bool {
	addr = embeddedIPv4(addr.Unmap().WithZone(""))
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

// embeddedIPv4 returns the IPv4 address that a NAT64 or 6to4 address leads to,
// and any other address unchanged.
func embeddedIPv4(addr netip.Addr) netip.Addr {
	b := addr.As16()
	switch {
	case nat64Prefix.Contains(addr):
		return netip.AddrFrom4([4]byte(b[12:16]))
	case sixToFourNet.Contains(addr):
		return netip.AddrFrom4([4]byte(b[2:6]))
	}
	return addr
}

// ssrfDialControl returns a net.Dialer.Control function that rejects private
// addresses. It sees the address that is about to be connected to, for every
// connection, so neither a redirect nor a changing DNS answer gets around it.
func ssrfDialControl(isPrivate func(netip.AddrPort) bool) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("checking address %q: %w", address, err)
		}
		if isPrivate(ap) {
			return fmt.Errorf("%w: %s", uzerr.ErrPrivateAddress, ap.Addr())
		}
		return nil
	}
}

// PublicOnly returns a Fetcher that cannot connect to private addresses. Its
// requests fail with ErrPrivateAddress instead. It shares the cookies of f but
// not its connections, because those may lead to a private address.
func (f *Fetcher) PublicOnly() *Fetcher {
	f.publicOnce.Do(func() {
		client := *f.client
		client.Transport = newTransport(ssrfDialControl(f.isPrivate))
		f.public = &Fetcher{
			client:     &client,
			userAgent:  f.userAgent,
			obeyRobots: f.obeyRobots,
			robots:     robotsCache{rules: make(map[string]*robotsRules)},
			isPrivate:  f.isPrivate,
		}
	})
	return f.public
}

// TraceServer returns a context for a request to f and a function that reports,
// once there is a response, whether it came from a private address.
func (f *Fetcher) TraceServer(ctx context.Context) (traced context.Context, private func() bool) {
	var result atomic.Bool
	// Every redirect gets its own connection; the last one is what counts.
	traced = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			ap, err := netip.ParseAddrPort(info.Conn.RemoteAddr().String())
			result.Store(err == nil && f.isPrivate(ap))
		},
	})
	return traced, result.Load
}
