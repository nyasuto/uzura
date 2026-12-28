// Package network provides HTTP fetching for document loading.
package network

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	uzerr "github.com/nyasuto/uzura/internal/errors"
	"golang.org/x/net/http2"
)

// CookieJar is the interface for cookie storage, matching http.CookieJar.
type CookieJar = http.CookieJar

const (
	// DefaultUserAgent is the default User-Agent header sent with requests.
	// Uses a Chrome-like UA string to reduce bot detection.
	DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"

	// DefaultTimeout is the default request timeout.
	DefaultTimeout = 30 * time.Second

	// MaxRedirects is the maximum number of redirects to follow.
	MaxRedirects = 10

	// MaxRetries is the maximum number of retry attempts for transient errors.
	MaxRetries = 2

	// retryBaseDelay is the base delay for exponential backoff between retries.
	retryBaseDelay = 500 * time.Millisecond
)

// FetcherOptions configures a Fetcher.
type FetcherOptions struct {
	UserAgent     string
	Timeout       time.Duration
	EnableCookies bool
	// ObeyRobots refuses requests that robots.txt disallows for the name that
	// UserAgent starts with. They fail with ErrRobotsDisallowed. Requests to a
	// host whose robots.txt cannot be read fail, too, unless it answers 4xx.
	ObeyRobots bool
	// CookieJar provides an external cookie jar. When set, EnableCookies is
	// ignored and this jar is used directly.
	CookieJar CookieJar
	// IsPrivate replaces the rule for which addresses count as private, see
	// Fetcher.isPrivate. It is meant for tests.
	IsPrivate func(netip.AddrPort) bool
}

// Fetcher performs HTTP requests with redirect tracking and timeouts.
type Fetcher struct {
	client     *http.Client
	userAgent  string
	obeyRobots bool
	ownAddrs   func() ([]net.Addr, error) // the addresses of this machine

	isPrivateOverride func(netip.AddrPort) bool // see FetcherOptions.IsPrivate

	publicOnce sync.Once
	public     *Fetcher // see PublicOnly
}

// newTransport creates a transport with its own connections. control, if not
// nil, can reject an address before it is connected to. No proxy is used, not
// even one from the environment: control and TraceServer would see the address
// of the proxy instead of the server's, which would lift the restrictions of
// PublicOnly.
func newTransport(control func(network, address string, c syscall.RawConn) error) *http.Transport {
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		CipherSuites: []uint16{
			tls.TLS_AES_128_GCM_SHA256,
			tls.TLS_AES_256_GCM_SHA384,
			tls.TLS_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
		CurvePreferences: []tls.CurveID{
			tls.X25519,
			tls.CurveP256,
			tls.CurveP384,
		},
	}

	transport := &http.Transport{
		TLSClientConfig: tlsConfig,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
			Control:   control,
		}).DialContext,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	// Enable HTTP/2 support via ALPN negotiation.
	// Error is ignored since it only fails with incompatible transport settings.
	_ = http2.ConfigureTransport(transport)
	return transport
}

// NewFetcher creates a new Fetcher with the given options.
// If opts is nil, defaults are used.
func NewFetcher(opts *FetcherOptions) *Fetcher {
	ua := DefaultUserAgent
	timeout := DefaultTimeout

	if opts != nil {
		if opts.UserAgent != "" {
			ua = opts.UserAgent
		}
		if opts.Timeout > 0 {
			timeout = opts.Timeout
		}
	}

	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// Count per request chain: the client outlives a single navigation.
			if len(via) > MaxRedirects {
				return fmt.Errorf("%w: stopped after %d", uzerr.ErrTooManyRedirects, MaxRedirects)
			}
			updateSiteHeaders(req, via[len(via)-1])
			return nil
		},
	}

	if opts != nil && opts.CookieJar != nil {
		client.Jar = opts.CookieJar
	} else if opts != nil && opts.EnableCookies {
		jar, _ := cookiejar.New(nil)
		client.Jar = jar
	}

	obeyRobots := false
	if opts != nil {
		obeyRobots = opts.ObeyRobots
	}

	var isPrivate func(netip.AddrPort) bool
	if opts != nil {
		isPrivate = opts.IsPrivate
	}

	f := &Fetcher{
		client:     client,
		userAgent:  ua,
		obeyRobots: obeyRobots,
		ownAddrs:   net.InterfaceAddrs,

		isPrivateOverride: isPrivate,
	}
	client.Transport = f.transport(nil)
	return f
}

// transport returns what the client of f sends its requests with. See
// newTransport for control.
func (f *Fetcher) transport(control func(network, address string, c syscall.RawConn) error) http.RoundTripper {
	if f.obeyRobots {
		return newRobotsTransport(newTransport(control), f.client.Timeout)
	}
	return newTransport(control)
}

// Fetch retrieves the resource at the given URL.
// The caller must close the response body.
func (f *Fetcher) Fetch(url string) (*http.Response, error) {
	return f.FetchContext(context.Background(), url)
}

// FetchContext retrieves the resource at the given URL with context support.
// The caller must close the response body.
func (f *Fetcher) FetchContext(ctx context.Context, url string) (*http.Response, error) {
	return f.FetchContextWithHeaders(ctx, url, nil)
}

// FetchContextWithHeaders retrieves the resource with optional header overrides.
// Headers in extraHeaders are added to (or override) the default request headers.
// Transient errors are retried up to MaxRetries times with exponential backoff.
// The caller must close the response body.
func (f *Fetcher) FetchContextWithHeaders(ctx context.Context, url string, extraHeaders http.Header) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt <= MaxRetries; attempt++ {
		if attempt > 0 {
			delay := retryBaseDelay * (1 << (attempt - 1)) // 500ms, 1s
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("fetching %s: %w", url, ctx.Err())
			case <-time.After(delay):
			}
		}

		resp, err := f.doFetch(ctx, url, extraHeaders)
		if err == nil {
			// Retry on server errors (503 Service Unavailable, 429 Too Many Requests)
			if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusTooManyRequests {
				if attempt < MaxRetries {
					io.CopyN(io.Discard, resp.Body, maxDrainSize) //nolint:errcheck // drain body before retry
					resp.Body.Close()
					lastErr = fmt.Errorf("fetching %s: HTTP %d", url, resp.StatusCode)
					continue
				}
			}
			return resp, nil
		}

		if !isRetryable(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("fetching %s: %w", url, err)
		}
		lastErr = err
	}
	return nil, fmt.Errorf("fetching %s after %d retries: %w", url, MaxRetries, lastErr)
}

func (f *Fetcher) doFetch(ctx context.Context, url string, extraHeaders http.Header) (*http.Response, error) {
	return f.doRequest(ctx, http.MethodGet, url, http.NoBody, extraHeaders)
}

func (f *Fetcher) doRequest(ctx context.Context, method, url string, body io.Reader, extraHeaders http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-User", "?1")
	req.Header.Set("Upgrade-Insecure-Requests", "1")
	req.Header.Set("Connection", "keep-alive")
	setHeaders(req, extraHeaders)

	return f.client.Do(req)
}

// setHeaders adds h to the headers of req, replacing those with the same name.
func setHeaders(req *http.Request, h http.Header) {
	for k, vals := range h {
		for _, v := range vals {
			req.Header.Set(k, v)
		}
	}
}

// isRetryable returns true for transient network errors worth retrying.
func isRetryable(err error) bool {
	// These are final. The texts below could be in their URL.
	if err == nil || errors.Is(err, uzerr.ErrPrivateAddress) || errors.Is(err, uzerr.ErrRobotsDisallowed) ||
		errors.As(err, new(robotsStatusError)) {
		return false
	}
	// Connection reset, refused, timeout
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "EOF") ||
		strings.Contains(msg, "broken pipe")
}
