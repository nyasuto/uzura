package network

import (
	"encoding/hex"
	"fmt"
	"net/url"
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
				g.rules = append(g.rules, robotsRule{key == "allow", normalizePath(value)})
			}
		}
	}
	return groups
}

// allow reports whether userAgent may request u. The longest matching pattern
// decides, and an allow rule wins over a disallow rule of the same length.
func (r robotsRules) allow(userAgent string, u *url.URL) bool {
	target := u.EscapedPath()
	switch target {
	case "":
		target = "/"
	case "/robots.txt":
		return true
	}
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	// In a URL, unlike in a pattern, these two have no special meaning.
	target = strings.NewReplacer("*", "%2A", "$", "%24").Replace(normalizePath(target))

	allowed, longest := true, -1
	for _, rule := range r.rulesOf(userAgent) {
		if n := len(rule.pattern); (n > longest || n == longest && rule.allow) && matchRobots(rule.pattern, target) {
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
		for _, agent := range g.agents {
			switch {
			case name != "" && strings.EqualFold(agent, name):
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

// productToken returns the name that userAgent starts with, for example Bot for
// "Bot/1.0 (+https://example.com)". Only letters, _ and - can be part of it.
func productToken(userAgent string) string {
	end := strings.IndexFunc(userAgent, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '_' && c != '-'
	})
	if end < 0 {
		return userAgent
	}
	return userAgent[:end]
}

// normalizePath makes the ways to write the same path equal, by decoding the
// percent-encoding of all but the reserved characters. Those differ from their
// encoded forms: %2F is not a separator, and %2A in a pattern is no wildcard.
func normalizePath(s string) string {
	const reserved = "%:/?#[]@!$&'()*+,;="
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		c := byte('%') // a stray % stands for itself
		if i+2 < len(s) {
			if decoded, err := hex.DecodeString(s[i+1 : i+3]); err == nil {
				c = decoded[0]
				i += 2
			}
		}
		if strings.IndexByte(reserved, c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
