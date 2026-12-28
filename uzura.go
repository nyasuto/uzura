// Package uzura opens web pages, extracts their content in few tokens, and acts
// on them through links and forms. It is pure Go, without cgo, and renders
// nothing: there is no layout, no CSS and no screenshots.
//
// A [Browser] keeps the cookies, a [Page] is read, and an [Element] of it is
// clicked or filled in:
//
//	b := uzura.New()
//	p, err := b.Open(ctx, "https://example.com/login")
//	...
//	user, err := p.Find("#user")
//	...
//	_, err = user.Fill(ctx, "taro")
//
// The scripts of a page do not run unless it is opened with [WithScripts].
// Links, forms and cookies work without them.
//
// Like a browser, opening a page also requests its favicon and the headers of
// its stylesheets and scripts, in the background.
//
// Before v1, an update may break the API. The README says how to adapt.
package uzura

import (
	"context"
	"io"
	"time"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/page"
)

// Browser opens pages that share their cookies, and so a login. Use one Browser
// per user or account, and keep it: each has its own connections, which stay open
// for 90 seconds after the last use. It can be used by several goroutines at a
// time and does not have to be closed.
type Browser struct {
	fetcher *network.Fetcher
}

// Option changes how a Browser requests pages.
type Option func(*browserOptions)

type browserOptions struct {
	fetcher    network.FetcherOptions
	publicOnly bool
}

// WithUserAgent sets the User-Agent header. The default is that of a common
// browser.
func WithUserAgent(ua string) Option {
	return func(o *browserOptions) { o.fetcher.UserAgent = ua }
}

// WithTimeout limits the time of each request. The default is 30 seconds. To
// limit an operation as a whole, with its retries and scripts, use its context.
func WithTimeout(d time.Duration) Option {
	return func(o *browserOptions) { o.fetcher.Timeout = d }
}

// WithRobots makes requests fail with [ErrRobotsDisallowed] if robots.txt
// disallows them for the name that the User-Agent starts with. Without it,
// robots.txt is not looked at.
func WithRobots() Option {
	return func(o *browserOptions) { o.fetcher.ObeyRobots = true }
}

// WithPublicOnly makes requests fail with [ErrPrivateAddress] if they would
// connect to this machine, the local network or the metadata service of a cloud
// provider. Use it for URLs that others choose. Checking them beforehand is not
// enough, because a redirect or a changing DNS answer can still lead there.
func WithPublicOnly() Option {
	return func(o *browserOptions) { o.publicOnly = true }
}

// New returns a Browser without any cookies.
func New(opts ...Option) *Browser {
	o := browserOptions{fetcher: network.FetcherOptions{EnableCookies: true}}
	for _, opt := range opts {
		opt(&o)
	}
	f := network.NewFetcher(&o.fetcher)
	if o.publicOnly {
		f = f.PublicOnly()
	}
	return &Browser{fetcher: f}
}

// PageOption changes how a single Page behaves.
type PageOption func(*pageOptions)

type pageOptions struct{ scripts bool }

// WithScripts runs the scripts and the event attributes, such as onclick, of
// the page and of those it goes on to. Loading then takes longer, by up to 10
// seconds for the scripts of a page. ES modules and fetch are not supported.
//
// Scripts of a page on the internet cannot reach the local network on their own,
// but where a click, an entry or a submission leads is not restricted; for that
// there is [WithPublicOnly]. If a script tries to go on to another page and
// fails, the Page stays at the one before, without an error.
func WithScripts() PageOption {
	return func(o *pageOptions) { o.scripts = true }
}

// Open loads url, which has to be absolute, into a new Page. An HTTP status
// such as 404 is not an error, see [Page.StatusCode]. Whatever the server
// returns is read as HTML; see [Page.ContentType] to tell a PDF from a page.
//
// The url may lead to the local network, see [WithPublicOnly].
func (b *Browser) Open(ctx context.Context, url string, opts ...PageOption) (*Page, error) {
	var o pageOptions
	for _, opt := range opts {
		opt(&o)
	}
	p := &Page{page: page.New(&page.Options{
		Fetcher:       b.fetcher,
		EnableScripts: o.scripts,
		// The output of the program is not for what pages write to the console.
		VMOptions: []js.Option{js.WithWriter(io.Discard)},
	})}
	if err := p.Goto(ctx, url); err != nil {
		return nil, err
	}
	return p, nil
}
