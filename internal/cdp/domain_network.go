package cdp

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/nyasuto/uzura/internal/page"
)

// maxScriptBodies limits the memory for the scripts of one page. Beyond it,
// clients can still see that a script was loaded, but not what is in it.
const maxScriptBodies = 20 << 20

// NetworkDomain handles CDP Network domain methods.
type NetworkDomain struct {
	*pageState
	mu         sync.Mutex
	bodies     map[string][]byte // response bodies of the current document, by request ID
	scriptSize int               // of the scripts in bodies
}

func newNetworkDomain(s *pageState) *NetworkDomain {
	return &NetworkDomain{pageState: s, bodies: make(map[string][]byte)}
}

// Register adds Network domain handlers to the registry.
func (d *NetworkDomain) Register(r HandlerRegistry) {
	r.HandleSession("Network.enable", d.enable)
	r.Handle("Network.getResponseBody", d.getResponseBody)
}

func (d *NetworkDomain) enable(sess *Session, _ json.RawMessage) (json.RawMessage, []Event, error) {
	d.page.SetNetworkObserver(func(evt page.NetworkEvent) { d.handleNetworkEvent(sess, evt) })
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

func (d *NetworkDomain) getResponseBody(params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		RequestID string `json:"requestId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	d.mu.Lock()
	body, ok := d.bodies[p.RequestID]
	d.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("no response body for request %s", p.RequestID)
	}

	r, err := json.Marshal(map[string]interface{}{
		"body":          string(body),
		"base64Encoded": false,
	})
	return r, err
}

func (d *NetworkDomain) handleNetworkEvent(sess *Session, evt page.NetworkEvent) {
	switch evt.Type {
	case page.NetworkRequestWillBeSent:
		d.sendRequestWillBeSent(sess, evt)
	case page.NetworkResponseReceived:
		d.sendResponseReceived(sess, evt)
	case page.NetworkLoadingFinished:
		d.storeBody(evt)
		d.sendLoadingFinished(sess, evt)
	case page.NetworkLoadingFailed:
		d.sendLoadingFailed(sess, evt)
	}
}

func (d *NetworkDomain) sendRequestWillBeSent(sess *Session, evt page.NetworkEvent) {
	headers := make(map[string]string)
	for k, v := range evt.Headers {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}

	_ = sess.SendEvent("Network.requestWillBeSent", map[string]interface{}{
		"requestId":   evt.RequestID,
		"loaderId":    evt.LoaderID,
		"documentURL": evt.DocumentURL,
		"timestamp":   evt.Timestamp,
		"type":        evt.Resource,
		"frameId":     frameID,
		"request": map[string]interface{}{
			"url":     evt.URL,
			"method":  evt.Method,
			"headers": headers,
		},
	})
}

func (d *NetworkDomain) sendResponseReceived(sess *Session, evt page.NetworkEvent) {
	headers := make(map[string]string)
	for k, v := range evt.RespHeaders {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}

	_ = sess.SendEvent("Network.responseReceived", map[string]interface{}{
		"requestId": evt.RequestID,
		"loaderId":  evt.LoaderID,
		"timestamp": evt.Timestamp,
		"type":      evt.Resource,
		"frameId":   frameID,
		"response": map[string]interface{}{
			"url":        evt.URL,
			"status":     evt.StatusCode,
			"statusText": evt.StatusText,
			"headers":    headers,
			"mimeType":   evt.MimeType,
		},
	})
}

func (d *NetworkDomain) sendLoadingFinished(sess *Session, evt page.NetworkEvent) {
	_ = sess.SendEvent("Network.loadingFinished", map[string]interface{}{
		"requestId":         evt.RequestID,
		"timestamp":         evt.Timestamp,
		"encodedDataLength": evt.EncodedDataLength,
	})
}

func (d *NetworkDomain) sendLoadingFailed(sess *Session, evt page.NetworkEvent) {
	_ = sess.SendEvent("Network.loadingFailed", map[string]interface{}{
		"requestId": evt.RequestID,
		"timestamp": evt.Timestamp,
		"type":      evt.Resource,
		"errorText": evt.ErrorText,
	})
}

func (d *NetworkDomain) storeBody(evt page.NetworkEvent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if evt.Resource == page.ResourceDocument {
		clear(d.bodies)
		d.scriptSize = 0
	} else if d.scriptSize += len(evt.Body); d.scriptSize > maxScriptBodies {
		return
	}
	d.bodies[evt.RequestID] = evt.Body
}
