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
		return nil, fmt.Errorf("posting to %s: %w", url, err)
	}
	return resp, nil
}

// FetchScript retrieves the source text of an external script.
func (f *Fetcher) FetchScript(ctx context.Context, url string, headers http.Header) (string, error) {
	h := http.Header{
		"Accept":         {"*/*"},
		"Sec-Fetch-Dest": {"script"},
		"Sec-Fetch-Mode": {"no-cors"},
	}
	for k, v := range headers {
		h[k] = v
	}
	resp, err := f.doFetch(ctx, url, h)
	if err != nil {
		return "", fmt.Errorf("fetching script %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("fetching script %s: HTTP %d", url, resp.StatusCode)
	}
	if err := DecompressResponse(resp); err != nil {
		return "", fmt.Errorf("decompressing script %s: %w", url, err)
	}
	src, err := io.ReadAll(io.LimitReader(resp.Body, MaxScriptSize+1))
	if err != nil {
		return "", fmt.Errorf("reading script %s: %w", url, err)
	}
	if len(src) > MaxScriptSize {
		return "", fmt.Errorf("script %s is larger than %d bytes", url, MaxScriptSize)
	}
	return string(src), nil
}
