// Package page orchestrates DOM, network, and JS execution
// for a single browsing page.
package page

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
)

var (
	requestCounter atomic.Int64
	pageIDCounter  atomic.Int64
)

// ErrPageClosed is returned when an operation is attempted on a closed page.
var ErrPageClosed = errors.New("page is closed")

// ErrSuperseded is returned by a navigation when another one of the same page
// starts before it is done.
var ErrSuperseded = errors.New("another navigation took over")

// NetworkEvent represents a network event emitted during page loading.
type NetworkEvent struct {
	Type      NetworkEventType
	RequestID string
	Resource  ResourceType
	// The document that the resource is, or that it is a part of.
	LoaderID, DocumentURL string
	URL                   string
	Method                string
	Headers               http.Header
	Timestamp             float64

	// Response fields (populated for ResponseReceived, LoadingFinished).
	StatusCode  int
	StatusText  string
	MimeType    string
	RespHeaders http.Header

	// LoadingFinished fields.
	EncodedDataLength int64

	// LoadingFailed fields.
	ErrorText string

	// Body stored for getResponseBody.
	Body   []byte
	Base64 bool
}

// ResourceType is what a request is for, in the words of CDP.
type ResourceType string

// The resources whose requests are observed and intercepted.
const (
	ResourceDocument ResourceType = "Document"
	ResourceScript   ResourceType = "Script"
)

// NetworkEventType identifies the kind of network event.
type NetworkEventType int

const (
	// NetworkRequestWillBeSent fires before the HTTP request.
	NetworkRequestWillBeSent NetworkEventType = iota
	// NetworkResponseReceived fires when response headers arrive.
	NetworkResponseReceived
	// NetworkLoadingFinished fires when the response body is fully read.
	NetworkLoadingFinished
	// NetworkLoadingFailed fires on a fetch error.
	NetworkLoadingFailed
)

// NetworkObserver is called for each network event during navigation. Scripts
// are fetched in parallel, so it must be safe for concurrent use.
type NetworkObserver func(evt NetworkEvent)

// CloseObserver is called when a page is closed.
type CloseObserver func(p *Page)

// Page represents a single browsing page (tab).
// It coordinates fetching, parsing, and DOM construction.
type Page struct {
	mu                 sync.Mutex
	id                 string
	ctx                context.Context
	cancel             context.CancelFunc
	fetcher            *network.Fetcher
	doc                *dom.Document
	url                string
	respHeaders        http.Header
	respStatusCode     int
	loadedAt           time.Time
	strandedBy         *StrandedError
	vm                 *js.VM
	vmOptions          []js.Option
	networkObserver    NetworkObserver
	requestInterceptor RequestInterceptor
	consoleObserver    js.ConsoleCallback
	closeObserver      CloseObserver
	closed             bool
	enableScripts      bool
	private            bool       // the document came from a private address
	scriptInterceptMu  sync.Mutex // held while the interceptor handles a script
	loaderID           string
	stopNavigation     context.CancelCauseFunc // of the latest navigation, or nil
}

// Options configures a Page.
type Options struct {
	Fetcher            *network.Fetcher
	VMOptions          []js.Option
	NetworkObserver    NetworkObserver
	RequestInterceptor RequestInterceptor
	// EnableScripts runs the code contained in pages: scripts and event
	// attributes such as onclick. It is off by default. Links, forms, cookies
	// and scripts passed to the VM by the caller work either way.
	EnableScripts bool
}

// New creates a new Page with the given options.
// If opts is nil or opts.Fetcher is nil, a default Fetcher is created.
func New(opts *Options) *Page {
	var f *network.Fetcher
	var vmOpts []js.Option
	var obs NetworkObserver
	var intercept RequestInterceptor
	enableScripts := false
	if opts != nil {
		if opts.Fetcher != nil {
			f = opts.Fetcher
		}
		vmOpts = opts.VMOptions
		obs = opts.NetworkObserver
		intercept = opts.RequestInterceptor
		enableScripts = opts.EnableScripts
	}
	if f == nil {
		f = network.NewFetcher(nil)
	}
	// Page scripts log on their own; stdout belongs to the program's output
	// (the MCP protocol, for one), so they write to stderr unless told otherwise.
	vmOpts = append([]js.Option{js.WithWriter(os.Stderr)}, vmOpts...)
	if !enableScripts {
		vmOpts = append(vmOpts, js.WithoutEventAttributes())
	}
	id := fmt.Sprintf("page-%d", pageIDCounter.Add(1))
	ctx, cancel := context.WithCancel(context.Background())
	p := &Page{
		id:                 id,
		ctx:                ctx,
		cancel:             cancel,
		fetcher:            f,
		networkObserver:    obs,
		requestInterceptor: intercept,
		enableScripts:      enableScripts,
	}
	// First, so that an option of the caller takes precedence.
	p.vmOptions = append([]js.Option{js.WithConsoleCallback(p.emitConsole)}, vmOpts...)
	return p
}

// ID returns the unique identifier for this page.
func (p *Page) ID() string {
	return p.id
}

// Context returns the page's context, which is canceled when the page is closed.
func (p *Page) Context() context.Context {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ctx
}

// SetCloseObserver sets a callback invoked when this page is closed.
func (p *Page) SetCloseObserver(obs CloseObserver) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeObserver = obs
}

// Close releases all resources held by this page (VM, DOM, observers).
// After Close, the page must not be used.
func (p *Page) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	obs := p.closeObserver
	cancel := p.cancel
	vm := p.vm
	p.vm = nil
	p.doc = nil
	p.url = ""
	p.respHeaders = nil
	p.respStatusCode = 0
	p.networkObserver = nil
	p.consoleObserver = nil
	p.requestInterceptor = nil
	p.closeObserver = nil
	p.cancel = nil
	p.mu.Unlock()

	if vm != nil {
		vm.End()
	}

	// Cancel the page context to abort any in-flight operations.
	if cancel != nil {
		cancel()
	}

	if obs != nil {
		obs(p)
	}
	return nil
}

// IsClosed returns whether this page has been closed.
func (p *Page) IsClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *Page) emit(evt NetworkEvent) {
	p.mu.Lock()
	obs := p.networkObserver
	p.mu.Unlock()
	if obs != nil {
		obs(evt)
	}
}

// SetNetworkObserver sets the network observer callback.
func (p *Page) SetNetworkObserver(obs NetworkObserver) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.networkObserver = obs
}

// SetConsoleObserver sets the callback for what scripts write to the console.
func (p *Page) SetConsoleObserver(obs js.ConsoleCallback) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.consoleObserver = obs
}

func (p *Page) emitConsole(vm *js.VM, method string, args []goja.Value) {
	p.mu.Lock()
	obs := p.consoleObserver
	p.mu.Unlock()
	if obs != nil {
		obs(vm, method, args)
	}
}

// SetRequestInterceptor sets or clears the request interceptor.
// When set, every request is passed to the interceptor before fetching.
func (p *Page) SetRequestInterceptor(i RequestInterceptor) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requestInterceptor = i
}

// Document returns the current DOM Document, or nil if no page is loaded.
func (p *Page) Document() *dom.Document {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.doc
}

// URL returns the URL of the currently loaded page.
func (p *Page) URL() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.url
}

// LoaderID identifies the navigation that loaded the current document. It is
// the ID of the request for the document, or "" before the first navigation.
func (p *Page) LoaderID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.loaderID
}

// ResponseHeaders returns the HTTP response headers from the last navigation.
func (p *Page) ResponseHeaders() http.Header {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.respHeaders
}

// ResponseStatusCode returns the HTTP status code from the last navigation.
func (p *Page) ResponseStatusCode() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.respStatusCode
}

// LoadedAt returns when the current document was loaded.
func (p *Page) LoadedAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.loadedAt
}

// StrandedBy returns where the scripts of the page wanted to go in vain during
// the load of the current document or the last action on it, or nil.
func (p *Page) StrandedBy() *StrandedError {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.strandedBy
}

// VM returns the JavaScript VM, creating one if needed.
func (p *Page) VM() *js.VM {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.vm == nil {
		p.vm = js.New(p.vmOptions...)
		if p.doc != nil {
			js.BindDocument(p.vm, p.doc)
			p.vm.SetURL(p.url)
		}
	}
	return p.vm
}
