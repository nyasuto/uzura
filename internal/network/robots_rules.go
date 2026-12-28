package network

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// robotsRules are the groups of a robots.txt, as defined by RFC 9309.
type robotsRules []robotsGroup

type robotsGroup struct {
	agents []string // product tokens, or "*"
	rules  []robotsRule
}

type robotsRule struct {
	allow   bool
	pattern string // see normalizePath, may contain * and a final $
}

// length is the number of characters that the pattern has without encoding.
func (r robotsRule) length() int {
	return len(r.pattern) - 2*strings.Count(r.pattern, "%") // each starts a %XX
}

func parseRobots(text string) robotsRules {
	var groups robotsRules
	inAgents := false // whether the line before named an agent, too
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r", "\n")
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
			if value != "*" {
				value = productToken(value)
			}
			g.agents = append(g.agents, value)
			inAgents = true
		case "allow", "disallow":
			inAgents = false
			// An empty pattern matches nothing.
			if len(groups) > 0 && value != "" {
				g := &groups[len(groups)-1]
				g.rules = append(g.rules, robotsRule{key == "allow", normalizePath(value, true)})
			}
		}
	}
	return groups
}

// allow reports whether userAgent may request u. The longest matching pattern
// decides, and an allow rule wins over a disallow rule of the same length.
func (r robotsRules) allow(userAgent string, u *url.URL) bool {
	target := &url.URL{Path: "/" + strings.TrimPrefix(normalizePath(u.EscapedPath(), false), "/")}
	// The server sees the path without . and .., so a pattern with them never matches.
	path := target.ResolveReference(target).Path
	if path == "/robots.txt" {
		return true
	}
	if u.RawQuery != "" {
		path += "?" + normalizePath(u.RawQuery, false)
	}

	allowed, longest := true, -1
	for _, rule := range r.rulesOf(userAgent) {
		if n := rule.length(); (n > longest || n == longest && rule.allow) && matchRobots(rule.pattern, path) {
			allowed, longest = rule.allow, n
		}
	}
	return allowed
}

// rulesOf returns the rules of every group that names userAgent, or those for
// "*" if there is none.
func (r robotsRules) rulesOf(userAgent string) []robotsRule {
	name := productToken(userAgent)
	var own, other []robotsRule
	named := false
	for _, g := range r {
		// Each group counts once, even if it repeats an agent 10,000 times.
		if name != "" && slices.ContainsFunc(g.agents, func(agent string) bool { return strings.EqualFold(agent, name) }) {
			named = true
			own = append(own, g.rules...)
		} else if slices.Contains(g.agents, "*") {
			other = append(other, g.rules...)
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

// productToken returns the name that userAgent starts with, for example Bot for
// "Bot/1.0 (+https://example.com)". RFC 9309 has no digits in names, but bots do.
func productToken(userAgent string) string {
	end := strings.IndexFunc(userAgent, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-'
	})
	if end < 0 {
		return userAgent
	}
	return userAgent[:end]
}

// normalizePath makes all ways to write a path or query equal, by decoding its
// percent-encoding. Only the characters that are special in a pattern are always
// encoded, unless they have that special meaning: any * and a final $ in a
// pattern. So both a$b and a%24b become a%24b.
func normalizePath(s string, pattern bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		special := pattern && (c == '*' || c == '$' && i == len(s)-1)
		if c == '%' && i+2 < len(s) { // any other % stands for itself
			if decoded, err := hex.DecodeString(s[i+1 : i+3]); err == nil {
				c = decoded[0]
				i += 2
			}
		}
		if !special && (c == '%' || c == '*' || c == '$') {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
