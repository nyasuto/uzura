package js

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dlclark/regexp2/v2"
	"github.com/nyasuto/uzura/internal/dom"
	"golang.org/x/net/idna"
)

// valueFormat describes the values of an input type that allows only some.
type valueFormat struct {
	example       string
	layouts       []string // for time.Parse; numbers and weeks have none
	after, before string   // how messages compare values
}

var valueFormats = map[string]valueFormat{
	"number":         {"12.5", nil, "more", "less"},
	"date":           {"2026-01-31", []string{"2006-01-02"}, "later", "earlier"},
	"month":          {"2026-01", []string{"2006-01"}, "later", "earlier"},
	"week":           {"2026-W05", nil, "later", "earlier"},
	"time":           {"13:30", []string{"15:04", "15:04:05"}, "later", "earlier"},
	"datetime-local": {"2026-01-31T13:30", []string{"2006-01-02T15:04", "2006-01-02T15:04:05"}, "later", "earlier"},
}

var weekFormat = regexp.MustCompile(`^\d{4}-W(0[1-9]|[1-4]\d|5[0-3])$`)

func (f valueFormat) valid(value string) bool {
	switch f.example {
	case "12.5":
		return parseNumber(value) != nil
	case "2026-W05":
		return weekFormat.MatchString(value)
	}
	for _, layout := range f.layouts {
		if _, err := time.Parse(layout, value); err == nil {
			return true
		}
	}
	return false
}

// less compares two valid values. Dates and times sort as text.
func (f valueFormat) less(a, b string) bool {
	if x, y := parseNumber(a), parseNumber(b); x != nil && y != nil {
		return x.Cmp(y) < 0
	}
	return a < b
}

var numberFormat = regexp.MustCompile(`^-?(\d+|\d*\.\d+)([eE][+-]?\d+)?$`)

// parseNumber parses a number as HTML writes it, or returns nil.
func parseNumber(s string) *big.Rat {
	if !numberFormat.MatchString(s) {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	// Going through float64 keeps huge exponents from using up the memory.
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return r
}

func decimal(r *big.Rat) string {
	f, _ := r.Float64()
	return strconv.FormatFloat(f, 'g', -1, 64)
}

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

// matchesPattern checks a value against a pattern attribute. Like a browser it
// ignores patterns that are not valid. The page controls the pattern, so the
// fallback engine, which can backtrack for ever, has a time limit.
func matchesPattern(pattern, value string) bool {
	anchored := "^(?:" + pattern + ")$"
	if re, err := regexp.Compile(anchored); err == nil {
		return re.MatchString(value)
	}
	re, err := regexp2.Compile(anchored, regexp2.ECMAScript)
	if err != nil {
		return true
	}
	re.MatchTimeout = 500 * time.Millisecond
	ok, err := re.MatchString(value)
	return ok || err != nil
}
