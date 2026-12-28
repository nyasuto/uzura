package network

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
)

// MaxScriptSize is the largest external script body that is accepted.
const MaxScriptSize = 10 * 1024 * 1024

// PostContext sends body to url with the POST method.
// Unlike FetchContextWithHeaders it never retries: the server may already have
// acted on a request whose response was lost, and repeating it could, for
// example, place an order twice.
// The caller must close the response body.
func (f *Fetcher) PostContext(ctx context.Context, url string, body []byte, headers http.Header) (*http.Response, error) {
	resp, err := f.doRequest(ctx, http.MethodPost, url, bytes.NewReader(body), headers)
	if err != nil {
		return nil, fmt.Errorf("posting to %s: %w", Redact(url), err)
	}
	return resp, nil
}

// FetchScript retrieves an external script, whatever its status is. The body of
// the response has been read, it is returned as src.
func (f *Fetcher) FetchScript(ctx context.Context, url string, headers http.Header) (resp *http.Response, src []byte, err error) {
	h := http.Header{
		"Accept":         {"*/*"},
		"Sec-Fetch-Dest": {"script"},
		"Sec-Fetch-Mode": {"no-cors"},
	}
	for k, v := range headers {
		h[k] = v
	}
	resp, err = f.doFetch(ctx, url, h)
	if err != nil {
		return nil, nil, fmt.Errorf("fetching: %w", err)
	}
	defer resp.Body.Close()
	if err = DecompressResponse(resp); err != nil {
		return nil, nil, fmt.Errorf("decompressing: %w", err)
	}
	src, err = io.ReadAll(io.LimitReader(resp.Body, MaxScriptSize+1))
	if err != nil {
		return nil, nil, fmt.Errorf("reading: %w", err)
	}
	if len(src) > MaxScriptSize {
		return nil, nil, fmt.Errorf("larger than %d bytes", MaxScriptSize)
	}
	return resp, src, nil
}
