package cdp

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/page"
)

const (
	frameID       = "main"
	mainContextID = 1
)

// pageState is what the domains that serve one page have in common.
type pageState struct {
	page    *page.Page
	objects *ObjectStore

	mu     sync.Mutex
	worlds []string // names of the isolated worlds, in the order of their IDs
}

func newPageState(p *page.Page) *pageState {
	return &pageState{page: p, objects: NewObjectStore()}
}

// withVM gives fn the VM of the page. Use it for everything that touches
// script values: that can run code of the page, which may throw or never end.
func (s *pageState) withVM(ctx context.Context, fn func(*js.VM) error) error {
	return s.page.WithVM(func(vm *js.VM) error {
		return vm.Guard(ctx, func() error { return fn(vm) })
	})
}

// world returns the execution context ID of an isolated world. The worlds are
// a formality for the client: all of them share the VM of the page.
func (s *pageState) world(name string) (id int, created bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, w := range s.worlds {
		if w == name {
			return mainContextID + 1 + i, false
		}
	}
	s.worlds = append(s.worlds, name)
	return mainContextID + len(s.worlds), true
}

// loaderID identifies the current document. Clients recognize a navigation by
// its change.
func (s *pageState) loaderID() string {
	if id := s.page.LoaderID(); id != "" {
		return id
	}
	return "loader-0"
}

func (s *pageState) frame() map[string]interface{} {
	url, title := s.page.URL(), ""
	if url == "" {
		url = "about:blank"
	}
	if doc := s.page.Document(); doc != nil {
		title = doc.Title()
	}
	return map[string]interface{}{
		"id":             frameID,
		"loaderId":       s.loaderID(),
		"url":            url,
		"securityOrigin": url,
		"mimeType":       "text/html",
		"name":           title,
	}
}

// navigationEvents tells the client that the page shows a new document, which
// has finished loading.
func (s *pageState) navigationEvents() []Event {
	ts := float64(time.Now().UnixMilli()) / 1000.0
	url := s.page.URL()
	lifecycle := func(name string) Event {
		return newEvent("Page.lifecycleEvent", map[string]interface{}{
			"frameId": frameID, "loaderId": s.loaderID(), "name": name, "timestamp": ts,
		})
	}
	stamp := map[string]interface{}{"timestamp": ts}

	events := []Event{
		lifecycle("init"),
		newEvent("Runtime.executionContextsCleared", struct{}{}),
		newEvent("Page.frameNavigated", map[string]interface{}{"frame": s.frame(), "type": "Navigation"}),
		contextCreatedEvent(mainContextID, url, ""),
	}
	s.mu.Lock()
	for i, name := range s.worlds {
		events = append(events, contextCreatedEvent(mainContextID+1+i, url, name))
	}
	s.mu.Unlock()
	return append(events,
		lifecycle("DOMContentLoaded"),
		newEvent("Page.domContentEventFired", stamp),
		lifecycle("load"),
		newEvent("Page.loadEventFired", stamp),
		newEvent("Page.frameStoppedLoading", map[string]interface{}{"frameId": frameID}),
	)
}

// contextCreatedEvent announces the main context, or with a name an isolated
// world.
func contextCreatedEvent(id int, origin, name string) Event {
	kind := "default"
	if name != "" {
		kind = "isolated"
	}
	return newEvent("Runtime.executionContextCreated", map[string]interface{}{
		"context": map[string]interface{}{
			"id":     id,
			"origin": origin,
			"name":   name,
			"auxData": map[string]interface{}{
				"isDefault": name == "",
				"type":      kind,
				"frameId":   frameID,
			},
		},
	})
}

func newEvent(method string, params interface{}) Event {
	data, _ := json.Marshal(params)
	return Event{Method: method, Params: data}
}
