package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

// robotsTransport refuses requests that the robots.txt of their host disallows.
// It sees every request of its client, so redirects, scripts and resource hints
// obey the rules as well as the page itself.
type robotsTransport struct {
	next   http.RoundTripper
	client *http.Client // fetches robots.txt itself, over next

	now func() time.Time // replaced by tests

	mu    sync.Mutex // guards the map only, never held while fetching
	sites map[string]*robotsSite
}

const (
	// robotsMaxAge is how long rules count (RFC 9309, section 2.4).
	robotsMaxAge = 24 * time.Hour
	// robotsFailureAge is how long a failing server is left alone.
	robotsFailureAge = time.Minute
)

// robotsSite is the robots.txt of one origin. lock holds a value while a
// request fetches or reads the rules; unlike a mutex it can be waited for with a
// deadline.
type robotsSite struct {
	lock    chan struct{}
	expires time.Time // of the answer below; zero if there is none yet
	rules   robotsRules
	failed  error // a robotsStatusError, see fetchRules
}

// robotsStatusError is the status of a robots.txt that the server failed to
// serve.
type robotsStatusError int

func (e robotsStatusError) Error() string { return fmt.Sprintf("HTTP %d", int(e)) }

func newRobotsTransport(next http.RoundTripper, timeout time.Duration) *robotsTransport {
	return &robotsTransport{
		next:   next,
		client: &http.Client{Transport: next, Timeout: timeout},
		now:    time.Now,
		sites:  make(map[string]*robotsSite),
	}
}

// RoundTrip implements http.RoundTripper. The error for a disallowed request is
// ErrRobotsDisallowed.
func (t *robotsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.check(req); err != nil {
		if req.Body != nil {
			req.Body.Close() // a RoundTripper must, also on errors
		}
		return nil, err
	}
	return t.next.RoundTrip(req)
}

func (t *robotsTransport) check(req *http.Request) error {
	userAgent := req.Header.Get("User-Agent")
	rules, err := t.rulesFor(req.Context(), req.URL.Scheme+"://"+req.URL.Host, userAgent)
	if err != nil {
		return err
	}
	if !rules.allow(userAgent, req.URL) {
		return fmt.Errorf("%w: %s", uzerr.ErrRobotsDisallowed, req.URL)
	}
	return nil
}

// rulesFor returns the rules of origin. The server is asked until it answers,
// and requests to the same origin wait for that. An answer is kept for a
// while even if it is a failure, so that the scripts of a page do not ask an
// overloaded server one after the other. If there is no answer, the next request tries again.
func (t *robotsTransport) rulesFor(ctx context.Context, origin, userAgent string) (robotsRules, error) {
	t.mu.Lock()
	site := t.sites[origin]
	if site == nil {
		site = &robotsSite{lock: make(chan struct{}, 1)}
		t.sites[origin] = site
	}
	t.mu.Unlock()

	select {
	case site.lock <- struct{}{}:
		defer func() { <-site.lock }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if !t.now().Before(site.expires) {
		rules, err := t.fetchRules(ctx, origin+"/robots.txt", userAgent)
		if err != nil {
			err = fmt.Errorf("reading robots.txt first: %w", err)
		}
		if status := robotsStatusError(0); err != nil && !errors.As(err, &status) {
			return nil, err
		}
		age := robotsMaxAge
		if err != nil {
			age = robotsFailureAge
		}
		site.rules, site.failed, site.expires = rules, err, t.now().Add(age)
	}
	return site.rules, site.failed
}

// fetchRules returns an error if the server fails or cannot be reached: what it
// disallows is unknown then, so nothing may be requested. A 4xx answer means
// that there are no rules (RFC 9309, sections 2.3.1.3 and 2.3.1.4).
func (t *robotsTransport) fetchRules(ctx context.Context, robotsURL, userAgent string) (robotsRules, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, robotsURL, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		return nil, robotsStatusError(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRobotsSize))
	if err != nil {
		return nil, err
	}
	return parseRobots(string(body)), nil
}
