package js

import (
	"net/url"
	"regexp"
	"strings"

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

// isURL reports whether s is an absolute URL to a browser. It accepts almost
// anything before and behind the server name, unlike net/url. The name itself
// is left to net/url, which differs in rare cases, such as https://%65x.com.
func isURL(s string) bool {
	s = strings.TrimSpace(s)
	if m := serverPart.FindStringSubmatch(s); m != nil {
		server := m[1][strings.LastIndex(m[1], "@")+1:]
		u, err := url.Parse("https://" + server)
		return err == nil && u.Hostname() != ""
	}
	return urlScheme.MatchString(s)
}
