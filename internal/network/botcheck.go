package network

import (
	"net/http"
	"strings"
)

// botCheckMarkers are strings in the pages that bot protection serves instead
// of the requested one. Ordinary pages can contain them too, so they count only
// on a refused request. What a site can embed itself, such as the Turnstile
// widget from challenges.cloudflare.com, is no sign at all: its own 403 page
// may have a login form with one.
var botCheckMarkers = []struct{ text, vendor string }{
	{"_cf_chl_opt", "Cloudflare"},
	{"attention required! | cloudflare", "Cloudflare"},
	{"captcha-delivery.com", "DataDome"},
	{"px-captcha", "HUMAN"},
}

// DetectBotCheck returns the name of the bot protection that answered in place
// of the site, or "" if there is no clear sign of one. A refusal alone is not
// a sign, nor is being served through Cloudflare: the site itself may have
// answered 403. body is called only if the headers do not settle the matter.
func DetectBotCheck(headers http.Header, statusCode int, body func() string) string {
	// Both headers are documented for telling a challenge from a real page:
	// https://developers.cloudflare.com/cloudflare-challenges/challenge-types/challenge-pages/detect-response/
	// https://docs.aws.amazon.com/waf/latest/developerguide/waf-captcha-and-challenge-actions.html
	if strings.EqualFold(headers.Get("Cf-Mitigated"), "challenge") {
		return "Cloudflare"
	}
	switch strings.ToLower(headers.Get("X-Amzn-Waf-Action")) {
	case "challenge", "captcha":
		return "AWS WAF"
	}

	switch statusCode {
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
	default:
		return ""
	}
	lower := strings.ToLower(body())
	for _, m := range botCheckMarkers {
		if strings.Contains(lower, m.text) {
			return m.vendor
		}
	}
	return ""
}
