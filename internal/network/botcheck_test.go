package network

import (
	"net/http"
	"testing"
)

func TestDetectBotCheck(t *testing.T) {
	tests := []struct {
		name    string
		headers http.Header
		status  int
		body    string
		want    string
	}{
		{"Cloudflare challenge header", http.Header{"Cf-Mitigated": {"challenge"}}, 403, "", "Cloudflare"},
		{"AWS WAF challenge", http.Header{"X-Amzn-Waf-Action": {"challenge"}}, 202, "", "AWS WAF"},
		{"AWS WAF CAPTCHA", http.Header{"X-Amzn-Waf-Action": {"captcha"}}, 405, "", "AWS WAF"},
		{"Cloudflare challenge script", nil, 503, `<script>window._cf_chl_opt={}</script>`, "Cloudflare"},
		{"Cloudflare block page", nil, 403, `<title>Attention Required! | Cloudflare</title>`, "Cloudflare"},
		{"DataDome", nil, 403, `<script src="https://ct.captcha-delivery.com/c.js"></script>`, "DataDome"},
		{"HUMAN", nil, 403, `<div id="px-captcha"></div>`, "HUMAN"},

		{"ordinary page", nil, 200, `<h1>Hello</h1>`, ""},
		{"login form with a Turnstile widget", http.Header{"Cf-Ray": {"1"}}, 200,
			`<form><script src="https://challenges.cloudflare.com/turnstile/v0/api.js"></script></form>`, ""},
		{"the site's own 403 behind Cloudflare", http.Header{"Cf-Ray": {"1"}, "Server": {"cloudflare"}}, 403, `<h1>Members only</h1>`, ""},
		{"the site's own 403 with a Turnstile widget", http.Header{"Cf-Ray": {"1"}}, 403,
			`<h1>Members only</h1><form><script src="https://challenges.cloudflare.com/turnstile/v0/api.js"></script></form>`, ""},
		{"site down behind Cloudflare", http.Header{"Cf-Ray": {"1"}, "Server": {"cloudflare"}}, 503, `<p>Maintenance. Ray ID: 1</p>`, ""},
		{"missing article about px-captcha", nil, 404, `px-captcha`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DetectBotCheck(tt.headers, tt.status, func() string { return tt.body })
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
