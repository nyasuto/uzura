package network

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

// robotsTransport refuses requests that the robots.txt of their host disallows.
// It sees every request of its client, so redirects, scripts and resource hints
// obey the rules as well as the page itself.
type robotsTransport struct {
	next      http.RoundTripper
	client    *http.Client // fetches robots.txt itself, over next
	userAgent string

	mu    sync.Mutex
	rules map[string]robotsRules // by origin; empty rules allow everything
}

func newRobotsTransport(next http.RoundTripper, userAgent string, timeout time.Duration) *robotsTransport {
	return &robotsTransport{
		next:      next,
		client:    &http.Client{Transport: next, Timeout: timeout},
		userAgent: userAgent,
		rules:     make(map[string]robotsRules),
	}
}

// RoundTrip implements http.RoundTripper. The error for a refused request is
// ErrRobotsDisallowed.
func (t *robotsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rules, err := t.rulesFor(req.Context(), req.URL.Scheme+"://"+req.URL.Host)
	if err == nil && !rules.allow(t.userAgent, req.URL) {
		err = fmt.Errorf("%w: %s", uzerr.ErrRobotsDisallowed, req.URL)
	}
	if err != nil {
		if req.Body != nil {
			req.Body.Close() // a RoundTripper must, also on errors
		}
		return nil, err
	}
	return t.next.RoundTrip(req)
}

// rulesFor returns the rules of origin. A robots.txt that is missing or cannot
// be fetched allows everything. The lock is held while fetching, so that the
// scripts of a page do not each ask for the same file.
func (t *robotsTransport) rulesFor(ctx context.Context, origin string) (robotsRules, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if rules, ok := t.rules[origin]; ok {
		return rules, nil
	}
	body, err := t.fetchRobots(ctx, origin+"/robots.txt")
	if ctx.Err() != nil {
		return nil, ctx.Err() // says nothing about the site, so it is not kept
	}
	var rules robotsRules
	if err == nil {
		rules = parseRobots(body)
	}
	t.rules[origin] = rules
	return rules, nil
}

func (t *robotsTransport) fetchRobots(ctx context.Context, robotsURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, robotsURL, http.NoBody)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", t.userAgent)
	resp, err := t.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRobotsSize))
	return string(body), err
}

// robotsRules are the groups of a robots.txt, as defined by RFC 9309.
type robotsRules []robotsGroup

type robotsGroup struct {
	agents []string
	rules  []robotsRule
}

type robotsRule struct {
	allow   bool
	pattern string // unescaped, may contain * and a final $
}

func parseRobots(text string) robotsRules {
	var groups robotsRules
	inAgents := false // whether the line before named an agent, too
	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(line, "#")
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		key = strings.ToLower(strings.TrimSpace(key))
		switch key {
		case "user-agent":
			if !inAgents {
				groups = append(groups, robotsGroup{})
			}
			g := &groups[len(groups)-1]
			g.agents = append(g.agents, value)
			inAgents = true
		case "allow", "disallow":
			inAgents = false
			// An empty pattern matches nothing.
			if len(groups) > 0 && value != "" {
				g := &groups[len(groups)-1]
				g.rules = append(g.rules, robotsRule{key == "allow", unescapePath(value)})
			}
		}
	}
	return groups
}

// allow reports whether userAgent may request u. The longest matching pattern
// decides, and an allow rule wins over a disallow rule of the same length.
func (r robotsRules) allow(userAgent string, u *url.URL) bool {
	target := u.EscapedPath()
	if target == "" {
		target = "/"
	}
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	target = unescapePath(target)

	allowed, longest := true, -1
	for _, rule := range r.rulesOf(userAgent) {
		if n := len(rule.pattern); (n > longest || n == longest && rule.allow) && matchRobots(rule.pattern, target) {
			allowed, longest = rule.allow, n
		}
	}
	return allowed
}

// rulesOf returns the rules of every group that names userAgent, or those for
// "*" if there is none. Only the name before the version counts.
func (r robotsRules) rulesOf(userAgent string) []robotsRule {
	name, _, _ := strings.Cut(userAgent, "/")
	var own, other []robotsRule
	named := false
	for _, g := range r {
		for _, agent := range g.agents {
			switch {
			case strings.EqualFold(agent, name):
				named = true
				own = append(own, g.rules...)
			case agent == "*":
				other = append(other, g.rules...)
			}
		}
	}
	if named {
		return own
	}
	return other
}

// matchRobots reports whether target starts with pattern, in which * stands for
// any text and a final $ for the end of target.
func matchRobots(pattern, target string) bool {
	pattern, toEnd := strings.CutSuffix(pattern, "$")
	first, rest, wildcard := strings.Cut(pattern, "*")
	target, ok := strings.CutPrefix(target, first)
	if !ok || !wildcard {
		return ok && (!toEnd || target == "")
	}
	parts := strings.Split(rest, "*")
	if toEnd {
		last := parts[len(parts)-1]
		if target, ok = strings.CutSuffix(target, last); !ok {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	for _, part := range parts {
		if _, target, ok = strings.Cut(target, part); !ok {
			return false
		}
	}
	return true
}

// unescapePath decodes percent-encoding, so that both ways to write a character
// compare as equal. It returns s unchanged if it is not valid.
func unescapePath(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}
