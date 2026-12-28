package cdp

import (
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/page"
)

// SetupOptions configures the pages created by Setup.
type SetupOptions struct {
	// EnableScripts runs the code contained in pages. See page.Options.
	EnableScripts bool
}

// Setup creates a fully wired Page and registers all CDP domains on the server.
// It returns the Page so callers can use it for further operations.
func Setup(s *Server, opts SetupOptions) *page.Page {
	fetcher := network.NewFetcher(nil)
	newPage := func() *page.Page {
		return page.New(&page.Options{
			Fetcher:       fetcher,
			VMOptions:     []js.Option{js.WithBoxes()},
			EnableScripts: opts.EnableScripts,
		})
	}

	targets := NewTargetDomain(s, func() (*page.Page, error) { return newPage(), nil })
	targets.SetPageSetup(func(p *page.Page, sc *handlerScope) { registerPage(p, sc) })
	targets.Register(s)
	registerStubs(s) // sessions use them too

	// Clients that name no session work with the first page.
	p := newPage()
	targets.AddPage(p, "default-context")
	registerPage(p, s)
	return p
}

// registerPage lets the handlers of r work with p. A domain of p sends its
// events to the client that enabled it last.
func registerPage(p *page.Page, r HandlerRegistry) {
	state := newPageState(p)
	for _, domain := range []interface{ Register(HandlerRegistry) }{
		&PageDomain{state}, newDOMDomain(state), newInputDomain(state),
		&RuntimeDomain{state}, newNetworkDomain(state), newFetchDomain(state),
	} {
		domain.Register(r)
	}
}
