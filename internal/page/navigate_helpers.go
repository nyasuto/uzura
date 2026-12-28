package page

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"time"

	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
)

// Navigate loads the document at the given URL and runs its scripts.
// It performs: fetch → decode → parse → DOM construction → scripts, and then
// follows any navigation the scripts asked for.
func (p *Page) Navigate(ctx context.Context, url string) error {
	return p.navigate(ctx, &js.Navigation{Method: http.MethodGet, URL: url}, "")
}

// load fetches one document and makes it the current one. initiator is the URL
// of the page that caused the request, or "" when the caller asked for it.
// It returns the navigation requested by the scripts of the new document.
func (p *Page) load(ctx context.Context, nav *js.Navigation, initiator string) (*js.Navigation, error) {
	url := nav.URL
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrPageClosed
	}
	pageCtx := p.ctx
	interceptor := p.requestInterceptor
	p.mu.Unlock()

	// Merge caller context with page context: canceled if either is done.
	mergedCtx, mergedCancel := mergeContexts(ctx, pageCtx)
	defer mergedCancel()
	ctx = mergedCtx

	reqID := fmt.Sprintf("req-%d", requestCounter.Add(1))
	now := nowFunc()

	p.emit(NetworkEvent{
		Type:      NetworkRequestWillBeSent,
		RequestID: reqID,
		URL:       url,
		Method:    nav.Method,
		Timestamp: now(),
	})

	fetchURL := url
	headerOverrides := p.navigationHeaders(nav, initiator)

	// Request interception hook.
	if interceptor != nil {
		result, iErr := interceptor(ctx, InterceptedRequest{
			RequestID: reqID,
			URL:       url,
			Method:    nav.Method,
			Stage:     StageRequest,
		})
		if iErr != nil {
			p.emitFailed(reqID, url, now(), iErr.Error())
			return nil, fmt.Errorf("navigate %s: intercept: %w", url, iErr)
		}
		if result != nil {
			switch result.Action {
			case InterceptFail:
				reason := result.ErrorReason
				if reason == "" {
					reason = "BlockedByClient"
				}
				p.emitFailed(reqID, url, now(), reason)
				return nil, fmt.Errorf("navigate %s: blocked by client (%s)", url, reason)
			case InterceptFulfill:
				return p.handleFulfill(ctx, reqID, url, now, result)
			case InterceptContinue:
				if result.URL != "" {
					fetchURL = result.URL
				}
				if result.Headers != nil {
					// Merge interceptor headers with Referer (interceptor wins on conflict).
					if headerOverrides == nil {
						headerOverrides = make(http.Header)
					}
					for k, vals := range result.Headers {
						headerOverrides[k] = vals
					}
				}
			}
		}
	}

	private := false
	resp, err := p.send(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		// Called for every redirect; the last one delivers the document.
		GotConn: func(info httptrace.GotConnInfo) { private = isPrivatePeer(info.Conn) },
	}), nav, fetchURL, headerOverrides)
	if err != nil {
		p.emitFailed(reqID, url, now(), err.Error())
		return nil, fmt.Errorf("navigate %s: %w", url, err)
	}
	defer resp.Body.Close()

	statusCode := resp.StatusCode
	respHeaders := resp.Header
	respURL := resp.Request.URL.String()
	docURL := url
	if resp.Request.Response != nil { // redirected
		docURL = respURL
	}
	mimeType := mimeFromHeader(resp.Header)

	if decompErr := network.DecompressResponse(resp); decompErr != nil {
		return nil, fmt.Errorf("navigate decompress %s: %w", url, decompErr)
	}

	reader, err := network.DecodeResponse(resp)
	if err != nil {
		return nil, fmt.Errorf("navigate decode %s: %w", url, err)
	}
	bodyBytes, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("navigate read %s: %w", url, err)
	}

	// Response-stage interception.
	if interceptor != nil {
		result, iErr := interceptor(ctx, InterceptedRequest{
			RequestID:       reqID,
			URL:             fetchURL,
			Method:          nav.Method,
			Stage:           StageResponse,
			StatusCode:      statusCode,
			ResponseHeaders: respHeaders,
			Body:            bodyBytes,
		})
		if iErr != nil {
			p.emitFailed(reqID, url, now(), iErr.Error())
			return nil, fmt.Errorf("navigate %s: response intercept: %w", url, iErr)
		}
		if result != nil {
			switch result.Action {
			case InterceptFail:
				reason := result.ErrorReason
				if reason == "" {
					reason = "BlockedByClient"
				}
				p.emitFailed(reqID, url, now(), reason)
				return nil, fmt.Errorf("navigate %s: blocked by client (%s)", url, reason)
			case InterceptFulfill:
				return p.handleFulfill(ctx, reqID, url, now, result)
			case InterceptContinue:
				if result.RespStatusCode > 0 {
					statusCode = result.RespStatusCode
				}
				if result.RespHeaders != nil {
					for k, v := range result.RespHeaders {
						respHeaders.Set(k, v)
					}
				}
			}
		}
	}

	p.emit(NetworkEvent{
		Type:        NetworkResponseReceived,
		RequestID:   reqID,
		URL:         respURL,
		Timestamp:   now(),
		StatusCode:  statusCode,
		StatusText:  http.StatusText(statusCode),
		MimeType:    mimeType,
		RespHeaders: respHeaders,
	})

	p.emit(NetworkEvent{
		Type:              NetworkLoadingFinished,
		RequestID:         reqID,
		Timestamp:         now(),
		EncodedDataLength: int64(len(bodyBytes)),
		Body:              bodyBytes,
	})

	return p.install(ctx, &document{
		body: bodyBytes, url: docURL, headers: respHeaders, status: statusCode, mimeType: mimeType, private: private,
	})
}

func (p *Page) emitFailed(reqID, url string, ts float64, errText string) {
	p.emit(NetworkEvent{
		Type:      NetworkLoadingFailed,
		RequestID: reqID,
		URL:       url,
		Timestamp: ts,
		ErrorText: errText,
	})
}

func (p *Page) handleFulfill(ctx context.Context, reqID, url string, now func() float64, result *InterceptResult) (*js.Navigation, error) {
	statusCode := result.ResponseCode
	if statusCode == 0 {
		statusCode = 200
	}
	respHeaders := make(http.Header)
	for k, v := range result.ResponseHeaders {
		respHeaders.Set(k, v)
	}

	p.emit(NetworkEvent{
		Type:        NetworkResponseReceived,
		RequestID:   reqID,
		URL:         url,
		Timestamp:   now(),
		StatusCode:  statusCode,
		StatusText:  http.StatusText(statusCode),
		MimeType:    respHeaders.Get("Content-Type"),
		RespHeaders: respHeaders,
	})
	p.emit(NetworkEvent{
		Type:              NetworkLoadingFinished,
		RequestID:         reqID,
		Timestamp:         now(),
		EncodedDataLength: int64(len(result.ResponseBody)),
		Body:              result.ResponseBody,
	})

	mimeType := mimeFromHeader(respHeaders)
	return p.install(ctx, &document{
		body: result.ResponseBody, url: url, headers: respHeaders, status: statusCode, mimeType: mimeType, mocked: true, private: isPrivateURL(url),
	})
}

func mimeFromHeader(h http.Header) string {
	mimeType, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	if mimeType == "" {
		return "text/html"
	}
	return mimeType
}

func nowFunc() func() float64 {
	return func() float64 {
		return float64(time.Now().UnixMilli()) / 1000.0
	}
}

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
