package network

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

func TestPrivateRanges(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"192.168.1.1", true},
		{"169.254.169.254", true}, // cloud metadata
		{"100.100.0.1", true},     // carrier NAT, Tailscale
		{"0.0.0.0", true},
		{"224.0.0.1", true},
		{"255.255.255.255", true},
		{"::1", true},
		{"::", true},
		{"fc00::1", true},
		{"fe80::1%eth0", true},
		{"ff02::1", true},
		{"::ffff:192.168.1.1", true},
		{"64:ff9b::c0a8:101", true}, // 192.168.1.1 through NAT64
		{"2002:c0a8:101::1", true},  // 192.168.1.1 through 6to4
		{"192.0.0.1", true},
		{"198.18.0.1", true},
		{"240.0.0.1", true},
		{"168.63.129.16", true}, // Azure
		{"64:ff9b:1::1", true},
		{"fec0::1", true},
		{"8.8.8.8", false},
		{"172.32.0.1", false},
		{"100.128.0.1", false},
		{"2606:2800::1", false},
		{"64:ff9b::808:808", false}, // 8.8.8.8 through NAT64
	}
	for _, tt := range tests {
		if got := NewFetcher(nil).isPrivate(netip.AddrPortFrom(netip.MustParseAddr(tt.addr), 80)); got != tt.want {
			t.Errorf("isPrivate(%s) = %v, want %v", tt.addr, got, tt.want)
		}
	}
}

// withOwnAddrs returns a Fetcher with the default rules on a machine that has
// these addresses.
func withOwnAddrs(t *testing.T, cidrs ...string) *Fetcher {
	t.Helper()
	var own []net.Addr
	for _, cidr := range cidrs {
		ip, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		own = append(own, &net.IPNet{IP: ip, Mask: n.Mask})
	}
	f := NewFetcher(nil)
	f.ownAddrs = func() ([]net.Addr, error) { return own, nil }
	return f
}

func TestOwnPublicAddresses(t *testing.T) {
	f := withOwnAddrs(t, "127.0.0.1/8", "203.0.113.7/24", "2001:db8:1:2::7/64", "2002:cb00:7109::1/48", "fe80::1/64")
	tests := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1", true},
		{"203.0.113.7", true},
		{"::ffff:203.0.113.7", true},
		{"64:ff9b::203.0.113.7", true}, // through NAT64
		{"2001:db8:1:2::7", true},
		{"2002:cb00:7109::1", true}, // 6to4
		// Could be strangers at the same hosting company, whose pages must not be trusted.
		{"203.0.113.8", false},
		{"2001:db8:1:2::8", false},
		{"8.8.8.8", false},
	}
	for _, tt := range tests {
		if got := f.isPrivate(netip.AddrPortFrom(netip.MustParseAddr(tt.addr), 80)); got != tt.want {
			t.Errorf("isPrivate(%s) = %v, want %v", tt.addr, got, tt.want)
		}
	}

	// The address is rejected before anything is sent.
	if _, err := f.PublicOnly().Fetch("http://203.0.113.7/"); !errors.Is(err, uzerr.ErrPrivateAddress) {
		t.Errorf("err = %v, want ErrPrivateAddress", err)
	}
}

func TestOwnAddressesByDefault(t *testing.T) {
	addrs, err := NewFetcher(nil).ownAddrs()
	if err != nil || len(addrs) == 0 {
		t.Errorf("own addresses = %v, err = %v", addrs, err)
	}
}

func TestTransportUsesNoProxy(t *testing.T) {
	if newTransport(nil).Proxy != nil {
		t.Error("private addresses cannot be told apart behind a proxy, see newTransport")
	}
}

func TestPublicOnly(t *testing.T) {
	reached := false
	private := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer private.Close()
	privateAddr := netip.MustParseAddrPort(private.Listener.Addr().String())
	var cookie string
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set":
			http.SetCookie(w, &http.Cookie{Name: "a", Value: "1", Path: "/"})
		case "/redirect":
			http.Redirect(w, r, private.URL, http.StatusFound)
		default:
			cookie = r.Header.Get("Cookie")
		}
	}))
	defer public.Close()

	ctx := context.Background()
	f := NewFetcher(&FetcherOptions{
		EnableCookies: true,
		IsPrivate:     func(ap netip.AddrPort) bool { return ap == privateAddr },
	})
	get := func(f *Fetcher, url string) error {
		resp, err := f.FetchContext(ctx, url)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	// Leave an open connection behind that the restricted fetcher must not use.
	if err := get(f, private.URL); err != nil || !reached {
		t.Fatalf("unrestricted: reached = %v, err = %v", reached, err)
	}
	reached = false

	start := time.Now()
	for _, url := range []string{private.URL, public.URL + "/redirect"} {
		if err := get(f.PublicOnly(), url); !errors.Is(err, uzerr.ErrPrivateAddress) {
			t.Errorf("GET %s: err = %v, want ErrPrivateAddress", url, err)
		}
		if _, err := f.PublicOnly().PostContext(ctx, url, nil, nil); !errors.Is(err, uzerr.ErrPrivateAddress) {
			t.Errorf("POST %s: err = %v, want ErrPrivateAddress", url, err)
		}
	}
	if reached {
		t.Error("the private server was reached")
	}
	if d := time.Since(start); d >= retryBaseDelay {
		t.Errorf("took %v: a rejected address must not be retried", d)
	}

	// Cookies are shared.
	if err := get(f, public.URL+"/set"); err != nil {
		t.Fatal(err)
	}
	if err := get(f.PublicOnly(), public.URL+"/show"); err != nil || cookie != "a=1" {
		t.Errorf("cookie = %q, err = %v", cookie, err)
	}
}

func TestPublicOnlyDefault(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	for _, url := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
		if _, err := NewFetcher(nil).PublicOnly().FetchContext(context.Background(), url); !errors.Is(err, uzerr.ErrPrivateAddress) {
			t.Errorf("%s: err = %v, want ErrPrivateAddress", url, err)
		}
	}
}
