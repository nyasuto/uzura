package page

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
	"golang.org/x/net/publicsuffix"
)

// maxScriptResponse is the largest response a page script can receive.
const maxScriptResponse = 10 * 1024 * 1024

// newVM creates the VM for a document. private says that the document comes
// from this machine or the local network, whose scripts may use that network.
func (p *Page) newVM(doc *dom.Document, docURL string, private bool) *js.VM {
	vm := js.New(p.vmOptions...)
	vm.SetStorage(p.localStorage, p.sessionStorage)
	vm.SetHTTPClient(p.scriptClient(docURL, private))
	if doc != nil {
		js.BindDocument(vm, doc)
		vm.SetURL(docURL)
	}
	return vm
}

// scriptClient returns the client for the requests that scripts of docURL make.
//
// CORS is not enforced: scripts can read the responses of other origins. Two
// rules keep a hostile page from using that for more than its own server could
// do. Cookies never go to another site, and a page from the internet cannot
// reach this machine or the local network.
func (p *Page) scriptClient(docURL string, private bool) js.HTTPClient {
	return func(ctx context.Context, r *js.HTTPRequest) (*js.HTTPResponse, error) {
		req := &network.ScriptRequest{
			Method:       r.Method,
			URL:          r.URL,
			Header:       scriptHeaders(r, docURL),
			Body:         r.Body,
			AllowPrivate: private,
			SendCookies:  func(u *url.URL) bool { return sendsCookies(r.Credentials, docURL, u) },
		}

		p.mu.Lock()
		interceptor := p.requestInterceptor
		p.mu.Unlock()
		if interceptor != nil {
			result, err := p.interceptSubresource(ctx, interceptor, r.Method, r.URL)
			if err != nil {
				return nil, fmt.Errorf("intercept: %w", err)
			}
			if result != nil {
				switch result.Action {
				case InterceptFail:
					return nil, fmt.Errorf("blocked by client")
				case InterceptFulfill:
					return mockedResponse(r.URL, result), nil
				case InterceptContinue:
					if result.URL != "" {
						req.URL = result.URL
					}
					for k, v := range result.Headers {
						req.Header[http.CanonicalHeaderKey(k)] = v
					}
				}
			}
		}

		resp, err := p.fetcher.DoScriptRequest(ctx, req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if err = network.DecompressResponse(resp); err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxScriptResponse+1))
		if err != nil {
			return nil, err
		}
		if len(body) > maxScriptResponse {
			return nil, fmt.Errorf("the response is larger than %d bytes", maxScriptResponse)
		}
		final := *resp.Request.URL
		final.Fragment, final.RawFragment = "", ""
		_, statusText, _ := strings.Cut(resp.Status, " ")
		return &js.HTTPResponse{
			Status:     resp.StatusCode,
			StatusText: statusText,
			URL:        final.String(),
			Redirected: resp.Request.Response != nil,
			Headers:    resp.Header,
			Body:       body,
		}, nil
	}
}

func mockedResponse(target string, result *InterceptResult) *js.HTTPResponse {
	status := result.ResponseCode
	if status == 0 {
		status = http.StatusOK
	}
	headers := make(http.Header)
	for k, v := range result.ResponseHeaders {
		headers.Set(k, v)
	}
	return &js.HTTPResponse{
		Status: status, StatusText: http.StatusText(status), URL: target, Headers: headers, Body: result.ResponseBody,
	}
}

// scriptHeaders adds to the headers of a script those that say where the
// request comes from.
func scriptHeaders(r *js.HTTPRequest, docURL string) http.Header {
	h := r.Headers.Clone()
	if h == nil {
		h = make(http.Header)
	}
	for k, v := range siteHeaders(r.URL, docURL) {
		h[k] = v
	}
	if h.Get("Sec-Fetch-Site") == "cross-site" {
		if u, err := url.Parse(r.URL); err == nil && sameSite(docURL, u) {
			h.Set("Sec-Fetch-Site", "same-site")
		}
	}
	if originOf(r.URL) != originOf(docURL) || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		h.Set("Origin", originOf(docURL))
	}
	return h
}

// sendsCookies reports whether a request of the page at docURL to target uses
// cookies. As in browsers that block third-party cookies, even "include" does
// not reach other sites.
func sendsCookies(mode js.Credentials, docURL string, target *url.URL) bool {
	switch mode {
	case js.CredentialsOmit:
		return false
	case js.CredentialsInclude:
		return sameSite(docURL, target)
	default:
		return js.Origin(target) == originOf(docURL)
	}
}

// sameSite reports whether target belongs to the same registrable domain as
// docURL and uses the same scheme.
func sameSite(docURL string, target *url.URL) bool {
	doc, err := url.Parse(docURL)
	if err != nil || doc.Scheme != target.Scheme || target.Host == "" {
		return false
	}
	a, b := strings.ToLower(doc.Hostname()), strings.ToLower(target.Hostname())
	if a == b {
		return true
	}
	if _, err := netip.ParseAddr(a); err == nil {
		return false
	}
	siteA, errA := publicsuffix.EffectiveTLDPlusOne(a)
	siteB, errB := publicsuffix.EffectiveTLDPlusOne(b)
	return errA == nil && errB == nil && siteA == siteB
}

// isPrivateURL reports whether a URL names this machine or an address in the
// local network, as far as that is visible without a DNS lookup.
func isPrivateURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	addr, err := netip.ParseAddr(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || (err == nil && network.IsPrivateAddr(addr))
}

// isPrivatePeer reports whether a connection leads to this machine or the
// local network.
func isPrivatePeer(conn net.Conn) bool {
	return conn != nil && network.IsPrivateHostPort(conn.RemoteAddr())
}
