package page

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
)

// Navigate loads the document at the given URL.
// It performs: fetch → decode → parse → DOM construction. With EnableScripts it
// then runs the scripts and follows any navigation they asked for. If that
// fails, the page stays at the last document that did load, and StrandedBy
// tells why; the error is only about the document at url.
func (p *Page) Navigate(ctx context.Context, url string) error {
	_, err := p.navigate(ctx, &js.Navigation{Method: http.MethodGet, URL: url, ByCaller: true}, "")
	return err
}

// load fetches one document and makes it the current one. initiator is the URL
// of the page that caused the request, or "" when the caller asked for it.
// It returns the navigation requested by the scripts of the new document.
func (p *Page) load(ctx context.Context, nav *js.Navigation, initiator string) (*js.Navigation, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrPageClosed
	}
	pageCtx := p.ctx
	p.mu.Unlock()

	// Merge caller context with page context: canceled if either is done.
	ctx, cancel := mergeContexts(ctx, pageCtx)
	defer cancel()

	reqID := newRequestID()
	d, err := p.observed(NetworkEvent{
		RequestID: reqID,
		Resource:  ResourceDocument,
		LoaderID:  reqID, DocumentURL: nav.URL,
		URL:    nav.URL,
		Method: nav.Method,
	}, func() (*document, error) { return p.fetchDocument(ctx, reqID, nav, initiator) })
	if err != nil {
		return nil, err
	}
	return p.install(ctx, d)
}

func newRequestID() string { return fmt.Sprintf("req-%d", requestCounter.Add(1)) }

// observed runs fetch and tells the network observer how it goes. Clients that
// intercept requests wait for these events, so everything that goes through
// the interceptor has to be fetched in here. req describes the request.
func (p *Page) observed(req NetworkEvent, fetch func() (*document, error)) (*document, error) {
	emit := func(eventType NetworkEventType, set func(*NetworkEvent)) {
		evt := req
		evt.Type, evt.Timestamp = eventType, now()
		set(&evt)
		p.emit(evt)
	}
	emit(NetworkRequestWillBeSent, func(*NetworkEvent) {})
	d, err := fetch()
	if err != nil {
		emit(NetworkLoadingFailed, func(evt *NetworkEvent) { evt.ErrorText = failureText(err) })
		return nil, err
	}
	emit(NetworkResponseReceived, func(evt *NetworkEvent) {
		evt.URL = d.responseURL
		evt.StatusCode, evt.StatusText = d.status, http.StatusText(d.status)
		evt.MimeType, evt.RespHeaders = d.mimeType, d.headers
	})
	emit(NetworkLoadingFinished, func(evt *NetworkEvent) {
		evt.Body, evt.EncodedDataLength = d.body, int64(len(d.body))
	})
	return d, nil
}

// blockedError is the failure of a request that an interceptor rejected.
type blockedError struct{ reason string }

func (e *blockedError) Error() string { return fmt.Sprintf("blocked by client (%s)", e.reason) }

// failureText returns the text of the event for a failed request. A client
// that blocked it gets back its own reason.
func failureText(err error) string {
	var blocked *blockedError
	if errors.As(err, &blocked) {
		return blocked.reason
	}
	return err.Error()
}

// fetchDocument gets the document for nav from the network or from the request
// interceptor. Its caller reports the outcome, see observed.
func (p *Page) fetchDocument(ctx context.Context, reqID string, nav *js.Navigation, initiator string) (*document, error) {
	target := nav.URL
	headers := p.navigationHeaders(nav, initiator)

	result, err := p.intercept(ctx, InterceptedRequest{
		RequestID: reqID,
		Resource:  ResourceDocument,
		URL:       nav.URL,
		Method:    nav.Method,
		Stage:     StageRequest,
	})
	if err != nil {
		return nil, err
	}
	switch result.Action {
	case InterceptFulfill:
		// No server is involved, so the page counts as a public one.
		return fulfilledDocument(reqID, nav.URL, result, false), nil
	case InterceptContinue:
		if result.URL != "" {
			target = result.URL
		}
		if headers == nil && result.Headers != nil {
			headers = make(http.Header)
		}
		for k, vals := range result.Headers { // the interceptor wins
			headers[k] = vals
		}
	}

	resp, private, err := p.send(ctx, nav, target, headers)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	d := &document{
		loaderID:    reqID,
		url:         nav.URL,
		responseURL: resp.Request.URL.String(),
		headers:     resp.Header,
		status:      resp.StatusCode,
		mimeType:    mimeFromHeader(resp.Header),
		private:     private,
	}
	if resp.Request.Response != nil { // redirected
		d.url = d.responseURL
	}
	if d.body, err = readBody(resp); err != nil {
		return nil, err
	}

	result, err = p.intercept(ctx, InterceptedRequest{
		RequestID:       reqID,
		Resource:        ResourceDocument,
		URL:             target,
		Method:          nav.Method,
		Stage:           StageResponse,
		StatusCode:      d.status,
		ResponseHeaders: d.headers,
		Body:            d.body,
	})
	if err != nil {
		return nil, err
	}
	switch result.Action {
	case InterceptFulfill:
		return fulfilledDocument(reqID, nav.URL, result, private), nil
	case InterceptContinue:
		if result.RespStatusCode > 0 {
			d.status = result.RespStatusCode
		}
		for k, v := range result.RespHeaders {
			d.headers.Set(k, v)
		}
	}
	return d, nil
}

// intercept asks the request interceptor, if there is one, what to do with req.
// The result is never nil; a request that it rejects is an error.
func (p *Page) intercept(ctx context.Context, req InterceptedRequest) (*InterceptResult, error) {
	p.mu.Lock()
	interceptor := p.requestInterceptor
	p.mu.Unlock()
	if interceptor == nil {
		return &InterceptResult{Action: InterceptContinue}, nil
	}
	result, err := interceptor(ctx, req)
	switch {
	case err != nil:
		return nil, fmt.Errorf("intercept: %w", err)
	case result == nil:
		return &InterceptResult{Action: InterceptContinue}, nil
	case result.Action == InterceptFail:
		reason := result.ErrorReason
		if reason == "" {
			reason = "BlockedByClient"
		}
		return nil, &blockedError{reason}
	}
	return result, nil
}

func readBody(resp *http.Response) ([]byte, error) {
	if err := network.DecompressResponse(resp); err != nil {
		return nil, fmt.Errorf("decompress: %w", err)
	}
	reader, err := network.DecodeResponse(resp)
	if err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return body, nil
}

// fulfilledDocument returns the document that an interceptor supplied for url.
// private says whether it replaces a response from a private address.
func fulfilledDocument(reqID, url string, result *InterceptResult, private bool) *document {
	d := &document{
		loaderID:    reqID,
		body:        result.ResponseBody,
		url:         url,
		responseURL: url,
		headers:     make(http.Header),
		status:      result.ResponseCode,
		mocked:      true,
		private:     private,
	}
	if d.status == 0 {
		d.status = http.StatusOK
	}
	for k, v := range result.ResponseHeaders {
		d.headers.Set(k, v)
	}
	d.mimeType = mimeFromHeader(d.headers)
	return d
}

func mimeFromHeader(h http.Header) string {
	mimeType, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	if mimeType == "" {
		return "text/html"
	}
	return mimeType
}

func now() float64 { return float64(time.Now().UnixMilli()) / 1000.0 }

// mergeContexts returns a context that is canceled when either parent is done.
func mergeContexts(ctx1, ctx2 context.Context) (context.Context, context.CancelFunc) {
	merged, cancel := context.WithCancel(ctx1)
	go func() {
		select {
		case <-ctx2.Done():
			cancel()
		case <-merged.Done():
		}
	}()
	return merged, cancel
}
