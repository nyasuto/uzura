package page

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nyasuto/uzura/internal/css"
	"github.com/nyasuto/uzura/internal/dom"
	uzerr "github.com/nyasuto/uzura/internal/errors"
	"github.com/nyasuto/uzura/internal/html"
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/origin"
)

const (
	// scriptTimeout limits the scripts of one page load, including fetching them.
	scriptTimeout = 10 * time.Second
	// SettleTime is how long timers may keep running after a load or an action.
	SettleTime = time.Second
	// maxClientRedirects limits navigations chained by scripts without any
	// action by the caller.
	maxClientRedirects = 10
)

// document is a fetched response: one that is about to become the current page,
// or a script of it.
type document struct {
	loaderID string // ID of the request that fetched it
	body     []byte
	url      string
	// responseURL is where the response came from. It differs from url if an
	// interceptor sent the request elsewhere.
	responseURL string
	headers     http.Header
	status      int
	mimeType    string
	mocked      bool // supplied by an interceptor, not by the network
	private     bool // came from a private address
}

// navigate loads nav and the navigations that page scripts chain to it. It
// reports whether the page moved. Once the first document is there, the
// request has been answered, and repeating it could submit a form twice. So a
// script that then leads nowhere does not make it fail; the page stays at the
// last document that did load, and StrandedBy tells why.
func (p *Page) navigate(ctx context.Context, nav *js.Navigation, initiator string) (moved bool, err error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	p.mu.Lock()
	if p.stopNavigation != nil {
		p.stopNavigation(ErrSuperseded)
	}
	p.stopNavigation = stop
	p.mu.Unlock()

	for hops := 0; ; hops++ {
		var next *js.Navigation
		if hops > maxClientRedirects {
			err = fmt.Errorf("%w: scripts kept navigating", uzerr.ErrTooManyRedirects)
		} else {
			next, err = p.load(ctx, nav, initiator)
		}
		moved = moved || err == nil

		switch {
		case p.IsClosed():
			// Whatever the error is, there is no document to return to.
			return moved, ErrPageClosed
		case errors.Is(context.Cause(ctx), ErrSuperseded):
			// What the page shows now is up to the other navigation.
			return moved, ErrSuperseded
		case err == nil && next == nil:
			return true, nil
		case err == nil:
			initiator = p.URL()
			nav = next
		case moved || !nav.ByCaller && errors.Is(err, uzerr.ErrPrivateAddress):
			stranded := &StrandedError{URL: nav.URL, Err: err}
			p.VM().ReportError(stranded)
			p.setStranded(stranded)
			return moved, nil
		default:
			return false, fmt.Errorf("navigate %s: %w", network.Redact(nav.URL), err)
		}
	}
}

// StrandedError tells where the scripts of a page wanted to go and why they
// did not get there.
type StrandedError struct {
	URL string
	Err error
}

// Error implements the error interface.
func (e *StrandedError) Error() string {
	return fmt.Sprintf("could not go on to %s: %s", e.URL, e.Reason())
}

// Unwrap returns the underlying error for errors.Is/As support.
func (e *StrandedError) Unwrap() error { return e.Err }

// Reason returns the cause without the URLs that a failed request repeats.
func (e *StrandedError) Reason() string {
	var failed *url.Error
	if errors.As(e.Err, &failed) {
		return failed.Err.Error()
	}
	return e.Err.Error()
}

func (p *Page) setStranded(err *StrandedError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.strandedBy = err
}

// install parses d, runs its scripts if they are enabled and publishes the result as the current
// document. Until then the page keeps showing the previous one, so the new VM
// is never used from two goroutines.
func (p *Page) install(ctx context.Context, d *document) (*js.Navigation, error) {
	doc, err := html.Parse(bytes.NewReader(d.body))
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	doc.SetQueryEngine(css.NewEngine())

	// Extract resource URLs while we still have exclusive access to the DOM
	// tree (no concurrent JS mutations).
	runScripts := p.enableScripts && isHTML(d.mimeType)
	resourceURLs := extractResourceURLs(doc, !runScripts)

	// Setting up a VM is a noticeable part of loading a small page, so a page
	// without code gets one only when the caller asks for it (see VM).
	var vm *js.VM
	var next *js.Navigation
	if runScripts && js.HasPageCode(doc) {
		vm = js.New(p.vmOptions...)
		js.BindDocument(vm, doc)
		vm.SetURL(d.url)
		p.runScripts(ctx, vm, d)
		next = vm.TakeNavigation()
	}

	pageCtx, err := p.publish(ctx, d, doc, vm)
	if err != nil {
		if vm != nil {
			vm.End()
		}
		return nil, err
	}

	// Fire background resource hint requests to mimic browser behavior.
	if !d.mocked {
		go p.sendResourceHints(pageCtx, d, resourceURLs)
	}
	return next, nil
}

// publish makes d the current document and returns the context of the page. It
// fails if the page was closed, or if ctx belongs to an outdated navigation.
func (p *Page) publish(ctx context.Context, d *document, doc *dom.Document, vm *js.VM) (pageCtx context.Context, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, ErrPageClosed
	}
	if errors.Is(context.Cause(ctx), ErrSuperseded) {
		return nil, ErrSuperseded
	}
	if p.vm != nil {
		defer p.vm.End() // it is bound to the previous document
	}
	p.doc = doc
	p.vm = vm
	p.url = d.url
	p.loaderID = d.loaderID
	p.private = d.private
	p.respHeaders = d.headers
	p.respStatusCode = d.status
	p.loadedAt = time.Now()
	p.strandedBy = nil
	return p.ctx, nil
}

// runScripts runs the page's scripts within their time limit. The external
// ones are downloaded in parallel but still run in order. Running out of time
// leaves the document as it is at that point; it does not fail the load.
func (p *Page) runScripts(ctx context.Context, vm *js.VM, d *document) {
	ctx, cancel := context.WithTimeout(ctx, scriptTimeout)
	fetches := p.prefetchScripts(ctx, vm.ExternalScripts(), d)
	defer func() {
		cancel()
		fetches.workers.Wait() // nothing of this page may outlast its load
	}()

	loader := func(ctx context.Context, url string) (string, error) {
		if f := fetches.byURL[url]; f != nil {
			if src, err := f.wait(ctx); !errors.Is(err, errNotPrefetched) {
				return src, err
			}
		}
		// Too much was waiting already, or an earlier script changed the src or
		// the base URL.
		return p.fetchScript(ctx, url, d)
	}
	err := vm.LoadScripts(ctx, loader)
	if err == nil {
		err = vm.RunTimers(ctx, SettleTime)
	}
	if err != nil {
		vm.ReportError(fmt.Errorf("scripts of %s stopped: %w", d.url, err))
	}
}

// fetchScript downloads an external script. A request interceptor can block,
// redirect or replace it, like any other request.
func (p *Page) fetchScript(ctx context.Context, scriptURL string, d *document) (string, error) {
	reqID := newRequestID()
	script, err := p.observed(NetworkEvent{
		RequestID: reqID,
		Resource:  ResourceScript,
		LoaderID:  d.loaderID, DocumentURL: d.url,
		URL:    scriptURL,
		Method: http.MethodGet,
	}, func() (*document, error) { return p.requestScript(ctx, reqID, scriptURL, d) })
	if err != nil {
		return "", fmt.Errorf("script %s: %w", scriptURL, err)
	}
	if script.status < 200 || script.status > 299 {
		return "", fmt.Errorf("script %s: HTTP %d", scriptURL, script.status)
	}
	return string(script.body), nil
}

// requestScript gets a script of d from the network or from the request
// interceptor. Its caller reports the outcome, see observed.
func (p *Page) requestScript(ctx context.Context, reqID, scriptURL string, d *document) (*document, error) {
	headers := network.SiteHeaders(scriptURL, d.url)
	fetcher := p.pageFetcher(d.private)

	result, err := p.interceptScript(ctx, reqID, scriptURL)
	if err != nil {
		return nil, err
	}
	switch result.Action {
	case InterceptFulfill:
		return fulfilledDocument(reqID, scriptURL, result, d.private), nil
	case InterceptContinue:
		if result.URL != "" && result.URL != scriptURL {
			scriptURL = result.URL
			fetcher = p.fetcher // chosen by the caller, not by the page
		}
		for k, v := range result.Headers {
			headers[k] = v
		}
	}
	resp, src, err := fetcher.FetchScript(ctx, scriptURL, headers)
	if err != nil {
		return nil, err
	}
	return &document{
		body:        src,
		responseURL: resp.Request.URL.String(),
		headers:     resp.Header,
		status:      resp.StatusCode,
		mimeType:    mimeFromHeader(resp.Header),
	}, nil
}

// pageFetcher returns the fetcher for what a page requests on its own: with
// its scripts, or as a resource hint. It cannot use the browser to get at the
// machine or the network it runs on, unless the page comes from there too, as
// with a local development server.
func (p *Page) pageFetcher(private bool) *network.Fetcher {
	if private {
		return p.fetcher
	}
	return p.fetcher.PublicOnly()
}

// interceptScript asks the interceptor about a script. Scripts are fetched in
// parallel, but an interceptor only ever has to handle one request at a time.
func (p *Page) interceptScript(ctx context.Context, reqID, scriptURL string) (*InterceptResult, error) {
	p.scriptInterceptMu.Lock()
	defer p.scriptInterceptMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return p.intercept(ctx, InterceptedRequest{
		RequestID: reqID,
		Resource:  ResourceScript,
		URL:       scriptURL,
		Method:    http.MethodGet,
		Stage:     StageRequest,
	})
}

// navigationHeaders returns the headers that say where a request comes from. A
// navigation that the caller asked for comes from nowhere, like a URL typed
// into a browser: the site must not learn which page was open before.
func (p *Page) navigationHeaders(nav *js.Navigation, initiator string) http.Header {
	if initiator == "" {
		return nil
	}
	h := network.SiteHeaders(nav.URL, initiator)
	if nav.Method == http.MethodPost {
		h.Set("Origin", originOf(initiator))
		h.Set("Content-Type", nav.ContentType)
	}
	return h
}

// send issues the request for a navigation. private reports whether the
// response came from a private address.
func (p *Page) send(ctx context.Context, nav *js.Navigation, target string, headers http.Header) (resp *http.Response, private bool, err error) {
	fetcher := p.fetcher
	// If an interceptor chose the target, it is the caller who wants to go there.
	if !nav.ByCaller && target == nav.URL {
		p.mu.Lock()
		fetcher = p.pageFetcher(p.private)
		p.mu.Unlock()
	}
	ctx, fromPrivate := fetcher.TraceServer(ctx)
	if nav.Method == http.MethodPost {
		resp, err = fetcher.PostContext(ctx, target, nav.Body, headers)
	} else {
		resp, err = fetcher.FetchContextWithHeaders(ctx, target, headers)
	}
	return resp, fromPrivate(), err
}

func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "null"
	}
	return origin.Of(u)
}

func isHTML(mimeType string) bool {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "text/html", "application/xhtml+xml":
		return true
	}
	return false
}
