package js

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Credentials says when a request made by a script carries cookies.
type Credentials string

// The credentials modes of the fetch standard.
const (
	CredentialsOmit       Credentials = "omit"
	CredentialsSameOrigin Credentials = "same-origin"
	CredentialsInclude    Credentials = "include"
)

// HTTPRequest is a request made by a page script. URL is absolute.
type HTTPRequest struct {
	Method      string
	URL         string
	Headers     http.Header
	Body        []byte
	Credentials Credentials
}

// HTTPResponse is the answer to an HTTPRequest, with the body decompressed.
type HTTPResponse struct {
	Status     int
	StatusText string
	URL        string // after redirects
	Redirected bool
	Headers    http.Header
	Body       []byte
}

// HTTPClient sends the requests of page scripts. It is called from several
// goroutines at once.
type HTTPClient func(ctx context.Context, req *HTTPRequest) (*HTTPResponse, error)

// maxParallelRequests limits how many requests of a page run at a time.
const maxParallelRequests = 8

var errNoNetwork = errors.New("no network access")

// SetHTTPClient sets the client behind fetch and XMLHttpRequest. Without one
// every request fails.
func (vm *VM) SetHTTPClient(c HTTPClient) { vm.client = c }

// Close cancels the requests that are still running. The VM can still be used,
// but its scripts have no network any more.
func (vm *VM) Close() { vm.endLife() }

// Closed is closed once Close was called.
func (vm *VM) Closed() <-chan struct{} { return vm.life.Done() }

// send runs req in the background and then calls done on the event loop.
// The returned function cancels the request; done is called all the same.
func (vm *VM) send(req *HTTPRequest, done func(*HTTPResponse, error)) context.CancelFunc {
	// The request may outlive the current guard, but not the page.
	ctx, cancel := context.WithCancel(vm.life)
	loop, client := vm.loop, vm.client
	loop.begin()
	go func() {
		var resp *HTTPResponse
		err := errNoNetwork
		if client != nil {
			select {
			case vm.slots <- struct{}{}:
				resp, err = client(ctx, req)
				<-vm.slots
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		loop.finish(func() {
			cancel()
			done(resp, err)
		})
	}()
	return cancel
}

// forbiddenHeaders are controlled by the browser. Letting a script set them
// would let it forge where a request comes from.
var forbiddenHeaders = map[string]bool{
	"Accept-Charset": true, "Accept-Encoding": true, "Access-Control-Request-Headers": true,
	"Access-Control-Request-Method": true, "Connection": true, "Content-Length": true,
	"Cookie": true, "Cookie2": true, "Date": true, "Dnt": true, "Expect": true, "Host": true,
	"Keep-Alive": true, "Origin": true, "Referer": true, "Set-Cookie": true, "Te": true,
	"Trailer": true, "Transfer-Encoding": true, "Upgrade": true, "Via": true,
}

func isForbiddenHeader(name string) bool {
	name = http.CanonicalHeaderKey(name)
	return forbiddenHeaders[name] || strings.HasPrefix(name, "Sec-") || strings.HasPrefix(name, "Proxy-")
}
