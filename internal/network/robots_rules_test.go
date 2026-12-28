package network

import (
	"net/url"
	"strings"
	"testing"
)

func TestRobotsRules(t *testing.T) {
	const bot = "TestBot/1.0"
	tests := []struct {
		name, robots, agent, path string
		want                      bool
	}{
		{"byte order mark", "\ufeffUser-agent: *\nDisallow: /a", bot, "/a", false},
		{"old mac lines", "User-agent: *\rDisallow: /a\r", bot, "/a", false},
		{"robots.txt itself", "User-agent: *\nDisallow: /", bot, "/robots.txt", true},
		{"empty file", "", bot, "/a", true},
		{"other path", "User-agent: *\nDisallow: /secret", bot, "/public", true},
		{"path", "User-agent: *\nDisallow: /secret", bot, "/secret", false},
		{"below path", "User-agent: *\nDisallow: /secret", bot, "/secret/page", false},
		{"whole site without path", "User-agent: *\nDisallow: /", bot, "", false},
		{"empty disallow", "User-agent: *\nDisallow:", bot, "/a", true},
		{"query", "User-agent: *\nDisallow: /find?q=", bot, "/find?q=x", false},
		{"no group", "Disallow: /", bot, "/a", true},
		{"windows lines and case", "USER-AGENT: testbot\r\nDISALLOW: /a\r\n", bot, "/a", false},
		{"comments and blank lines", "# all\nUser-agent: * # everyone\n\n# no\nDisallow: /a # this\n", bot, "/a", false},

		{"own group wins", "User-agent: *\nDisallow: /\n\nUser-agent: TestBot\nDisallow: /a", bot, "/b", true},
		{"own group blocks", "User-agent: TestBot\nDisallow: /a\n\nUser-agent: *\nAllow: /", bot, "/a", false},
		{"own empty group", "User-agent: *\nDisallow: /\n\nUser-agent: TestBot\nDisallow:", bot, "/a", true},
		{"shared group", "User-agent: Other\nUser-agent: TestBot\nDisallow: /a", bot, "/a", false},
		{"split group", "User-agent: TestBot\nDisallow: /a\nUser-agent: Other\nDisallow: /b\nUser-agent: TestBot\nDisallow: /c", bot, "/a", false},
		{"other agent", "User-agent: Other\nDisallow: /", bot, "/a", true},
		{"default agent", "User-agent: Mozilla\nDisallow: /a", DefaultUserAgent, "/a", false},

		{"agent with digits", "User-agent: 360Spider\nDisallow: /a", "360Spider/1.0", "/a", false},
		{"agent with comment", "User-agent: TestBot\nDisallow: /a", "TestBot (+http://example.com/bot)", "/a", false},
		{"agent with version in the file", "User-agent: TestBot/2.0\nDisallow: /a", bot, "/a", false},
		{"agent named later", "User-agent: TestBot\nDisallow: /a", "Mozilla/5.0 (compatible; TestBot/1.0)", "/a", true},
		{"agent without name", "User-agent:\nDisallow: /a", "1.0", "/a", true},

		{"longer allow", "User-agent: *\nDisallow: /a\nAllow: /a/b", bot, "/a/b/c", true},
		{"longer disallow", "User-agent: *\nAllow: /\nDisallow: /a", bot, "/a", false},
		{"same length", "User-agent: *\nDisallow: /a\nAllow: /a", bot, "/a", true},

		{"dollar counts once", "User-agent: *\nDisallow: /api/secret/\nAllow: /*?$format=", bot, "/api/secret/?$format=x", false},

		{"wildcard", "User-agent: *\nDisallow: /*/private", bot, "/u/1/private/x", false},
		{"wildcard without match", "User-agent: *\nDisallow: /*/private", bot, "/private", true},
		{"wildcards in order", "User-agent: *\nDisallow: /*b*a", bot, "/ab", true},
		{"end", "User-agent: *\nDisallow: /*.pdf$", bot, "/x.pdf.pdf", false},
		{"not at the end", "User-agent: *\nDisallow: /*.pdf$", bot, "/x.pdf?y", true},
		{"end without wildcard", "User-agent: *\nDisallow: /a$", bot, "/a", false},
		{"past end without wildcard", "User-agent: *\nDisallow: /a$", bot, "/ab", true},
		{"end used once", "User-agent: *\nDisallow: /ab*b$", bot, "/ab", true},

		{"encoded rule", "User-agent: *\nDisallow: /%E7%94%BA", bot, "/町", false},
		{"encoded path", "User-agent: *\nDisallow: /町", bot, "/%E7%94%BA", false},
		{"stray percent in rule", "User-agent: *\nDisallow: /100%", bot, "/100%25", false},
		{"stray percent in query", "User-agent: *\nDisallow: /%E7%94%BA", bot, "/%E7%94%BA?q=100%", false},
		{"literal dollar", "User-agent: *\nDisallow: /a%24", bot, "/a$b", false},
		{"literal dollar is no end", "User-agent: *\nDisallow: /a%24", bot, "/a", true},
		{"literal star", "User-agent: *\nDisallow: /a%2Ab", bot, "/a*b", false},
		{"literal star is no wildcard", "User-agent: *\nDisallow: /a%2Ab", bot, "/axb", true},
		{"encoded percent", "User-agent: *\nDisallow: /a%2A", bot, "/a%252A", true},
		{"dollar in the middle", "User-agent: *\nDisallow: /*?$filter=", bot, "/x?$filter=a", false},
		{"encoded dollar in URL", "User-agent: *\nDisallow: /a$b", bot, "/a%24b", false},
		{"encoded reserved in URL", "User-agent: *\nDisallow: /a?b[]=http://", bot, "/a?b%5B%5D=http%3A%2F%2Fx", false},
		{"encoded reserved in rule", "User-agent: *\nDisallow: /a?b=http%3A%2F%2Fx", bot, "/a?b=http://x", false},
		{"parent directory", "User-agent: *\nDisallow: /secret", bot, "/a/../secret", false},
		{"encoded parent directory", "User-agent: *\nDisallow: /secret", bot, "/a/%2e%2e/secret", false},
		{"trailing slash", "User-agent: *\nDisallow: /a/", bot, "/a/", false},
		{"double slash", "User-agent: *\nDisallow: //a", bot, "//a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse("http://example.com" + tt.path)
			if err != nil {
				t.Fatal(err)
			}
			if got := parseRobots(tt.robots).allow(tt.agent, u); got != tt.want {
				t.Errorf("allow(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// The product of agents and rules would take gigabytes for a 500 KB file.
func TestRobotsRepeatedAgent(t *testing.T) {
	groups := parseRobots(strings.Repeat("User-agent: *\nUser-agent: TestBot\n", 1000) + strings.Repeat("Allow: /a\n", 1000))
	for _, agent := range []string{"TestBot", "Other"} {
		if n := len(groups.rulesOf(agent)); n != 1000 {
			t.Errorf("%s has %d rules, want 1000", agent, n)
		}
	}
}
