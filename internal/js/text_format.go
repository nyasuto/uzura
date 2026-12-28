package js

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dlclark/regexp2/v2"
	"github.com/nyasuto/uzura/internal/dom"
	"golang.org/x/net/idna"
)

// emails splits the value of a field that takes several addresses.
func emails(el *dom.Element, value string) []string {
	if inputType(el) != "email" || !el.HasAttribute("multiple") {
		return []string{value}
	}
	parts := strings.Split(value, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// The expression that the HTML standard gives for email addresses.
var emailFormat = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$")

func isEmail(s string) bool {
	local, domain, _ := strings.Cut(strings.TrimSpace(s), "@")
	if ascii, err := idna.ToASCII(domain); err == nil {
		domain = ascii
	}
	return emailFormat.MatchString(local + "@" + domain)
}

var (
	urlScheme  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	serverPart = regexp.MustCompile(`^(?i:https?|wss?|ftp):[/\\]*([^/\\?#]*)`)
)

// isURL reports whether s is an absolute URL to a browser, which accepts
// almost anything behind the server name, unlike net/url.
func isURL(s string) bool {
	s = strings.TrimSpace(s)
	if m := serverPart.FindStringSubmatch(s); m != nil {
		u, err := url.Parse("https://" + m[1])
		return err == nil && u.Hostname() != ""
	}
	return urlScheme.MatchString(s)
}

// matchesPattern checks a value against a pattern attribute. Like a browser it
// ignores patterns that are not valid. This has to be the engine that runs the
// regular expressions of scripts: the one of Go also accepts most patterns,
// but \s and others mean something else there. The page controls the pattern,
// which can backtrack for ever, so there is a time limit.
func matchesPattern(pattern, value string) bool {
	re, err := regexp2.Compile("^(?:"+pattern+")$", regexp2.ECMAScript|regexp2.Unicode)
	if err != nil {
		return true
	}
	re.MatchTimeout = 500 * time.Millisecond
	ok, err := re.MatchString(value)
	return ok || err != nil
}
