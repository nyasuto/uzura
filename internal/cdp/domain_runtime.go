package cdp

import (
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/page"
)

// RuntimeDomain handles CDP Runtime domain methods.
type RuntimeDomain struct {
	*pageState
	session atomic.Pointer[Session] // set on enable for async events
}

// NewRuntimeDomain creates a RuntimeDomain wrapping the given page.
// If p is nil, call SetPage before use.
func NewRuntimeDomain(p *page.Page) *RuntimeDomain {
	return &RuntimeDomain{pageState: newPageState(p)}
}

// SetPage sets the page for this domain. Used when the page must be created
// after the domain (e.g. to wire up ConsoleCallback).
func (d *RuntimeDomain) SetPage(p *page.Page) {
	d.page = p
}

// Register adds Runtime domain handlers to the registry.
func (d *RuntimeDomain) Register(r HandlerRegistry) {
	r.HandleSession("Runtime.enable", d.enable)
	r.HandleSession("Runtime.evaluate", d.evaluate)
	r.HandleSession("Runtime.callFunctionOn", d.callFunctionOn)
	r.HandleSession("Runtime.releaseObject", d.releaseObject)
}

func (d *RuntimeDomain) enable(sess *Session, _ json.RawMessage) (json.RawMessage, []Event, error) {
	d.session.Store(sess)
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

// ConsoleCallback returns a js.ConsoleCallback that emits Runtime.consoleAPICalled events.
func (d *RuntimeDomain) ConsoleCallback() js.ConsoleCallback {
	return func(method string, args []interface{}) {
		sess := d.session.Load()
		if sess == nil {
			return
		}
		remoteArgs := d.objects.SerializeForConsole(args)
		evt := map[string]interface{}{
			"type":               method,
			"args":               remoteArgs,
			"executionContextId": mainContextID,
			"timestamp":          float64(time.Now().UnixMilli()) / 1000.0,
		}
		_ = sess.SendEvent("Runtime.consoleAPICalled", evt)
	}
}

func (d *RuntimeDomain) buildExceptionDetails(errMsg string) map[string]interface{} {
	return map[string]interface{}{
		"exceptionId":  1,
		"text":         "Uncaught",
		"lineNumber":   0,
		"columnNumber": 0,
		"exception": RemoteObject{
			Type:        "object",
			Subtype:     "error",
			ClassName:   "Error",
			Description: errMsg,
		},
	}
}

func (d *RuntimeDomain) makeExceptionThrownEvent(details map[string]interface{}) *Event {
	ts := float64(time.Now().UnixMilli()) / 1000.0
	evtData, err := json.Marshal(map[string]interface{}{
		"timestamp":        ts,
		"exceptionDetails": details,
	})
	if err != nil {
		return nil
	}
	return &Event{Method: "Runtime.exceptionThrown", Params: evtData}
}
