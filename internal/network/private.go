package network

import (
	"context"
	"fmt"
	"net/http/httptrace"
	"net/netip"
	"slices"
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
	netip.MustParsePrefix("168.63.129.16/32"), // host services of Azure
	netip.MustParsePrefix("64:ff9b:1::/48"),   // NAT64 for local use
	netip.MustParsePrefix("fec0::/10"),
}

var (
	nat64Prefix  = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourNet = netip.MustParsePrefix("2002::/16")
)

// mayNotReach reports whether ap is off limits for what public pages request on
// their own. Besides private addresses this covers the public ones of this
// machine and of its IPv6 subnet: IPv6 gives one to every device at home, and
// some servers have a public IPv4 address of their own.
func (f *Fetcher) mayNotReach(ap netip.AddrPort) bool {
	if f.isPrivate != nil {
		return f.isPrivate(ap)
	}
	addr := normalize(ap.Addr())
	return isPrivateAddr(addr) || slices.ContainsFunc(f.ownPrefixes(), func(own netip.Prefix) bool {
		return own.Addr() == addr || own.Addr().Is6() && samePrefix64(own.Addr(), addr)
	})
}

// isTrustedHome reports whether a page from ap may use private addresses, like
// a local development server. It is stricter than mayNotReach: an IPv6 subnet
// at a hosting company can be shared by strangers.
func (f *Fetcher) isTrustedHome(ap netip.AddrPort) bool {
	if f.isPrivate != nil {
		return f.isPrivate(ap)
	}
	addr := normalize(ap.Addr())
	return isPrivateAddr(addr) || slices.ContainsFunc(f.ownPrefixes(), func(own netip.Prefix) bool {
		return own.Addr() == addr
	})
}

// ownPrefixes returns the addresses of this machine. If the system does not
// tell, the known address ranges are all there is to go by.
func (f *Fetcher) ownPrefixes() []netip.Prefix {
	addrs, err := f.ownAddrs()
	if err != nil {
		return nil
	}
	var own []netip.Prefix
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			own = append(own, p)
		}
	}
	return own
}

func samePrefix64(a, b netip.Addr) bool {
	p, err := a.Prefix(64)
	return err == nil && p.Contains(b)
}

// isPrivateAddr reports whether a normalized address is in a range that is not
// on the public internet: this machine, the local network, or the metadata
// service of a cloud provider. It does not know the public addresses of this
// machine, so callers want mayNotReach.
func isPrivateAddr(addr netip.Addr) bool {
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

// normalize returns the address that addr leads to in its shortest form.
func normalize(addr netip.Addr) netip.Addr {
	return embeddedIPv4(addr.Unmap().WithZone(""))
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
func ssrfDialControl(forbidden func(netip.AddrPort) bool) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("checking address %q: %w", address, err)
		}
		if forbidden(ap) {
			return fmt.Errorf("%w: %s", uzerr.ErrPrivateAddress, ap.Addr())
		}
		return nil
	}
}

// PublicOnly returns a Fetcher that cannot connect to addresses off the public
// internet. Its
// requests fail with ErrPrivateAddress instead. It shares the cookies of f but
// not its connections, because those may lead to a private address.
func (f *Fetcher) PublicOnly() *Fetcher {
	f.publicOnce.Do(func() {
		client := *f.client
		client.Transport = newTransport(ssrfDialControl(f.mayNotReach))
		f.public = &Fetcher{
			client:     &client,
			userAgent:  f.userAgent,
			obeyRobots: f.obeyRobots,
			robots:     robotsCache{rules: make(map[string]*robotsRules)},
			isPrivate:  f.isPrivate,
			ownAddrs:   f.ownAddrs,
		}
	})
	return f.public
}

// TraceServer returns a context for a request to f and a function that reports,
// once there is a response, whether it came from a place whose pages may use
// private addresses.
func (f *Fetcher) TraceServer(ctx context.Context) (traced context.Context, private func() bool) {
	var result atomic.Bool
	// Every redirect gets its own connection; the last one is what counts.
	traced = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			ap, err := netip.ParseAddrPort(info.Conn.RemoteAddr().String())
			result.Store(err == nil && f.isTrustedHome(ap))
		},
	})
	return traced, result.Load
}
