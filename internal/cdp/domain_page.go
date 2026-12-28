package cdp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nyasuto/uzura/internal/page"
)

// PageDomain handles CDP Page domain methods.
type PageDomain struct {
	*pageState
}

// NewPageDomain creates a PageDomain wrapping the given page.
func NewPageDomain(p *page.Page) *PageDomain {
	return &PageDomain{pageState: newPageState(p)}
}

// Register adds Page domain handlers to the registry.
func (d *PageDomain) Register(r HandlerRegistry) {
	r.HandleSession("Page.enable", d.enable)
	r.HandleSession("Page.navigate", d.navigate)
	r.HandleSession("Page.getFrameTree", d.getFrameTree)
	r.HandleSession("Page.addScriptToEvaluateOnNewDocument", d.addScript)
	r.HandleSession("Page.createIsolatedWorld", d.createIsolatedWorld)
}

func (d *PageDomain) enable(_ *Session, _ json.RawMessage) (json.RawMessage, []Event, error) {
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

func (d *PageDomain) navigate(sess *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}
	if p.URL == "" {
		return nil, nil, fmt.Errorf("url is required")
	}

	ctx, cancel := context.WithTimeout(sess.ctx, 30*time.Second)
	defer cancel()

	err := d.page.Navigate(ctx, p.URL)

	if err != nil {
		r, merr := json.Marshal(map[string]interface{}{
			"frameId":   frameID,
			"errorText": err.Error(),
		})
		return r, nil, merr
	}

	r, merr := json.Marshal(map[string]interface{}{
		"frameId":  frameID,
		"loaderId": d.loaderID(),
	})
	return r, d.navigationEvents(), merr
}

func (d *PageDomain) getFrameTree(_ *Session, _ json.RawMessage) (json.RawMessage, []Event, error) {
	r, err := json.Marshal(map[string]interface{}{
		"frameTree": map[string]interface{}{"frame": d.frame()},
	})
	return r, nil, err
}

// addScript only registers the world; scripts for new documents are not
// supported.
func (d *PageDomain) addScript(_ *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		WorldName string `json:"worldName"`
	}
	_ = json.Unmarshal(params, &p)

	r, err := json.Marshal(map[string]interface{}{"identifier": "1"})
	if err != nil || p.WorldName == "" {
		return r, nil, err
	}
	id, _ := d.world(p.WorldName)
	return r, []Event{contextCreatedEvent(id, "", p.WorldName)}, nil
}

func (d *PageDomain) createIsolatedWorld(_ *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		WorldName string `json:"worldName"`
	}
	_ = json.Unmarshal(params, &p)

	id := mainContextID
	var events []Event
	if p.WorldName != "" {
		var created bool
		if id, created = d.world(p.WorldName); created {
			events = append(events, contextCreatedEvent(id, "", p.WorldName))
		}
	}
	r, err := json.Marshal(map[string]interface{}{"executionContextId": id})
	return r, events, err
}
