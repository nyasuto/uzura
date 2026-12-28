package js

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidationOnSubmit(t *testing.T) {
	const button = `<button id="x">go</button>`
	tests := []struct {
		name, body string
		fill       string // typed into #f before the click, if not empty
		want       string // part of the error, "" = submitted
	}{
		{"required", `<input id="f" name="q" required>`, "", `input[name="q"]: Please fill out this field.`},
		{"required, filled", `<input id="f" name="q" required>`, "a", ""},
		{"required but disabled", `<input required disabled>`, "", ""},
		{"required but readonly", `<input required readonly>`, "", ""},
		{"required in disabled fieldset", `<fieldset disabled><input required></fieldset>`, "", ""},
		{"required textarea", `<textarea id="f" required></textarea>`, "", "textarea#f: Please fill out"},
		{"required checkbox", `<input type="checkbox" name="ok" required>`, "", "Please check this box"},
		{"required file", `<input type="file" name="doc" required>`, "", "Please select a file"},
		{"required radio", `<input type="radio" name="r" value="1" required><input type="radio" name="r" value="2">`, "", "Please select one of these options."},
		{"required radio, other chosen", `<input type="radio" name="r" value="1" required><input type="radio" name="r" value="2" checked>`, "", ""},
		{"required select", `<select name="s" required><option value="">pick<option>a</select>`, "", "Please select an item"},
		{"required select, chosen", `<select id="f" required><option value="">pick<option>a</select>`, "a", ""},
		{"required select, empty value that is no placeholder", `<select required><option>a<option value="" selected>none</select>`, "", ""},
		{"email", `<input id="f" type="email">`, "taro", "Please enter an email address."},
		{"email ok", `<input id="f" type="email">`, "taro@example.com", ""},
		{"email list", `<input id="f" type="email" multiple>`, "a@example.com, b@example.com", ""},
		{"email list, one wrong", `<input id="f" type="email" multiple>`, "a@example.com, b", "Please enter an email address."},
		{"empty email", `<input type="email">`, "", ""},
		{"url", `<input id="f" type="url">`, "example.com", "Please enter a URL."},
		{"url ok", `<input id="f" type="url">`, "https://example.com", ""},
		{"pattern", `<input id="f" pattern="\d{3}" title="3 digits">`, "1234", "Please match the requested format. 3 digits"},
		{"pattern ok", `<input id="f" pattern="\d{3}">`, "123", ""},
		{"pattern with lookahead", `<input id="f" pattern="(?=.*\d).{4,}">`, "abcd", "requested format"},
		{"pattern that is not valid", `<input id="f" pattern="[">`, "a", ""},
		{"too short", `<input id="f" minlength="8" type="password">`, "abc", "at least 8 characters (you are using 3)"},
		{"too long", `<input id="f" maxlength="2">`, "日本語", "at most 2 characters"},
		{"short value from the page", `<input value="abc" minlength="8">`, "", ""},
		{"number", `<input id="f" type="number">`, "abc", "Please enter a valid value"},
		{"number below min", `<input id="f" type="number" min="10">`, "9", "Value must be 10 or more."},
		{"number above max", `<input id="f" type="number" max="10">`, "11", "Value must be 10 or less."},
		{"number off step", `<input id="f" type="number" min="1" step="5">`, "8", "1 plus a multiple of 5"},
		{"number on step", `<input id="f" type="number" step="0.1">`, "0.3", ""},
		{"number with default step", `<input id="f" type="number">`, "1.5", "multiple of 1"},
		{"number, any step", `<input id="f" type="number" step="any">`, "1.5", ""},
		{"number with huge exponent", `<input id="f" type="number">`, "1e999999999", "Please enter a valid value"},
		{"date", `<input id="f" type="date">`, "1/2/2026", "such as 2026-01-31"},
		{"date below min", `<input id="f" type="date" min="2026-04-01">`, "2026-03-31", "2026-04-01 or later"},
		{"week", `<input id="f" type="week" max="2026-W10">`, "2026-W09", ""},
		{"button outside the check", `<button required name="b">b</button>`, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm, doc, _ := newTestPage(t, `<form action="/done">`+tt.body+button+`</form>`)
			if tt.fill != "" {
				if err := vm.Fill(context.Background(), mustFind(t, doc, "#f"), tt.fill); err != nil {
					t.Fatal(err)
				}
			}
			err := vm.Click(context.Background(), mustFind(t, doc, "#x"))
			submitted := vm.TakeNavigation() != nil
			if tt.want == "" {
				if err != nil || !submitted {
					t.Fatalf("not submitted: %v", err)
				}
				return
			}
			var invalid *ValidationError
			if !errors.As(err, &invalid) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			if submitted {
				t.Error("the form was submitted")
			}
		})
	}
}

// Values that a page allows must pass, or its form cannot be sent at all.
func TestValueRestrictions(t *testing.T) {
	const alone = " plus a multiple of "
	tests := []struct {
		attrs, value string
		want         string // part of the message, "" = valid
	}{
		{`type="url"`, "https://example.com/100%", ""},
		{`type="url"`, "https://example.com/日本語 a?q=[1]#%", ""},
		{`type="url"`, "https://例え.jp", ""},
		{`type="url"`, "HTTPS://user:pw@example.com:8080", ""},
		{`type="url"`, "https://user:100%@example.com/", ""},
		{`type="url"`, "http:example.com", ""},
		{`type="url"`, "mailto:taro@example.com", ""},
		{`type="url"`, "https://", "Please enter a URL."},
		{`type="url"`, "https:///?q", "Please enter a URL."},
		{`type="url"`, "https://exa mple.com/", "Please enter a URL."},
		{`type="url"`, "https://example.com:port/", "Please enter a URL."},
		{`type="url"`, "//example.com/", "Please enter a URL."},

		{`pattern="\S+\s\S+"`, "山田　太郎", ""},
		{`pattern="\p{Script=Hiragana}+"`, "やまだ", ""},
		{`pattern="\p{Script=Hiragana}+"`, "ヤマダ", "requested format"},
		{`pattern="\p{sc=Han}+"`, "山田", ""},
		{`pattern="[\u{3041}-\u{3096}]+"`, "やまだ", ""},
		{`pattern="[\u3041-\u3096]+"`, "ヤマダ", "requested format"},
		{`pattern="."`, "😀", ""},
		{`pattern="\d+"`, "１２", "requested format"},
		{`pattern="a|b"`, "ab", "requested format"},
		{`pattern="[\w.+-]+@example"`, "a", ""}, // browsers ignore this one
		{`pattern="[\w.+\-]+@example"`, "a", "requested format"},

		{`type="time"`, "13:30", ""},
		{`type="time" step="1"`, "13:30:15", ""},
		{`type="time" step="0.001"`, "13:30:15.125", ""},
		{`type="time" step="any"`, "13:30:15.1234", "such as 13:30"},
		{`type="time"`, "9:30", "such as 13:30"},
		{`type="time"`, "24:00", "such as 13:30"},
		{`type="time" step="1" max="13:30"`, "13:30:00", ""},
		{`type="time" step="1" max="13:30"`, "13:30:01", "Value must be 13:30 or earlier."},
		{`type="time" step="900"`, "10:15", ""},
		{`type="time" step="900"`, "10:07", "00:00" + alone + "900 seconds"},
		{`type="time"`, "13:30:15", "00:00" + alone + "60 seconds"},
		{`type="time" min="22:00" max="06:00"`, "23:00", ""},
		{`type="time" min="22:00" max="06:00"`, "05:00", ""},
		{`type="time" min="22:00" max="06:00"`, "12:00", "Value must be 22:00 or later, or 06:00 or earlier."},

		{`type="date" min="2026-01-05" step="7"`, "2026-01-12", ""},
		{`type="date" min="2026-01-05" step="7"`, "2026-01-06", "2026-01-05" + alone + "7 days"},
		{`type="date" min="2026-02-01" max="2026-01-01"`, "2026-01-15", "2026-02-01 or later"},
		{`type="date" step="7"`, "1970-01-08", ""},
		{`type="date"`, "2026-02-29", "such as 2026-01-31"},
		{`type="date" min="soon"`, "2026-01-31", ""},
		{`type="month" step="3" min="2025-11"`, "2026-02", ""},
		{`type="month" step="3" min="2025-11"`, "2026-01", "3 months"},
		{`type="month" step="3"`, "1970-04", ""},
		{`type="month"`, "2026-13", "such as 2026-01"},
		{`type="week"`, "2026-W53", ""},
		{`type="week"`, "2025-W53", "such as 2026-W05"}, // 2025 has 52 weeks
		{`type="week" step="2"`, "1970-W03", ""},
		{`type="week" min="2026-W52" step="2"`, "2027-W01", ""},
		{`type="week" min="2026-W52" step="2"`, "2027-W02", "2 weeks"},
		{`type="datetime-local"`, "2026-01-31T13:30", ""},
		{`type="datetime-local"`, "2026-01-31 13:30", ""},
		{`type="datetime-local" max="2026-01-31T13:30"`, "2026-01-31T13:30:00", ""},
		{`type="datetime-local" max="2026-01-31T13:30"`, "2026-01-30T15:00", ""},
		{`type="datetime-local" max="2026-01-31T13:30"`, "2026-02-01T01:00", "or earlier"},
		{`type="datetime-local"`, "2026-01-31T13:30:15", "60 seconds"},
		{`type="datetime-local" step="3600"`, "2026-01-31T13:30", "1970-01-01T00:00" + alone + "3600 seconds"},
		{`type="datetime-local"`, "2026-01-31", "such as 2026-01-31T13:30"},

		{`type="number" min="10" max="10"`, "10", ""},
		{`type="number" value="3" step="5"`, "8", ""},
		{`type="number" step="0"`, "2", ""},
		{`type="number" min="10" max="1"`, "5", "Value must be 10 or more."},
		{`type="number" min="-1e2" step="1e1"`, "-90", ""},
	}
	for _, tt := range tests {
		t.Run(tt.attrs+" "+tt.value, func(t *testing.T) {
			vm, doc, _ := newTestPage(t, `<input id="f" `+tt.attrs+`>`)
			if err := vm.Fill(context.Background(), mustFind(t, doc, "#f"), tt.value); err != nil {
				t.Fatal(err)
			}
			got, err := vm.Eval(`document.getElementById("f").validationMessage`)
			if err != nil || (got == "") != (tt.want == "") || !strings.Contains(got.(string), tt.want) {
				t.Errorf("message = %q (%v), want %q", got, err, tt.want)
			}
		})
	}
}

// A page must not be able to keep us busy with its patterns.
func TestPatternsAreLimited(t *testing.T) {
	emails := func(pattern, value string, n int) string {
		return `<input type="email" multiple pattern="` + pattern + `" value="` + strings.Repeat(value+"@b,", n) + `x@y">`
	}
	for name, fields := range map[string]string{
		"slow to match":    strings.Repeat(emails("(a+)+b", strings.Repeat("a", 60), 10), 10),
		"slow to compile":  `<input value="x" pattern="` + strings.Repeat("(a?", 6000) + strings.Repeat(")*", 6000) + `">`,
		"many values":      emails(".*", "a", 100000),
		"not valid, often": strings.Repeat(emails(strings.Repeat("[a]", 333)+"(", "a", 1), 3000),
	} {
		t.Run(name, func(t *testing.T) {
			vm, doc, _ := newTestPage(t, `<form action="/done">`+fields+`<button id="x">go</button></form>`)
			start := time.Now()
			if err := vm.Click(context.Background(), mustFind(t, doc, "#x")); err != nil || vm.TakeNavigation() == nil {
				t.Errorf("not submitted: %v", err)
			}
			// Far above the budget, because a busy machine is slow outside of the
			// patterns, too. Without the budget, "slow to match" and, with -race as
			// in the CI, "not valid, often" would take more than 30 seconds.
			if d := time.Since(start); d > 5*patternBudget {
				t.Errorf("took %s", d)
			}
		})
	}
}

// The verdicts are those of new RegExp(pattern, "v").
func TestPatternSyntax(t *testing.T) {
	for _, valid := range []string{
		``, `\d{3}-\d{4}`, `[a-z.\-]+`, `[\-a]`, `[\w.\-]+@x`, `(?=.*\d)(?<!a)(?<year>\d+)\k<year>`, `a{2,}|b{1}?`, `[^^]`,
		`[\p{L}ー\u3041-\u{3096}]`, `(a)\1/`, `\2(?<x>a)(b)`, `\0a`, `[]`, `[^\]\[]`, `[\..]`, `a-b\/\.`, `[\b\@]`,
	} {
		if !isPatternSyntax(valid) {
			t.Errorf("%s is valid", valid)
		}
	}
	for _, invalid := range []string{
		`\d{3}\-\d{4}`, `[a-z.-]`, `[-a]`, `[^-a]`, `[\w-z]`, `[0-9()]`, `[a|b]`, `[a/b]`, `[{]`, `[a&&b]`, `[..]`, `[\...]`, `\_`, `\@`,
		`\1`, `(a)\2`, `(?:a)\1`, `(a)\99999999999999999999`, `\01`, `(?i)a`, `\A`, `\h`, `a)(b`, `(a`, `a]`, `}`, `a{`, `a{,5}`, `[`, `\`, `\u{}`, `\p{`,
	} {
		if isPatternSyntax(invalid) {
			t.Errorf("%s is not valid", invalid)
		}
	}
}

func TestDateTimeIsSentWithT(t *testing.T) {
	vm, doc, _ := newTestPage(t, `<form action="/done"><input type="datetime-local" name="d" value="2026-01-31 13:30"><button id="x">go</button></form>`)
	if err := vm.Click(context.Background(), mustFind(t, doc, "#x")); err != nil {
		t.Fatal(err)
	}
	if nav := vm.TakeNavigation(); nav == nil || !strings.HasSuffix(nav.URL, "/done?d=2026-01-31T13%3A30") {
		t.Errorf("navigation = %+v", nav)
	}
}

func TestValidationIsSkipped(t *testing.T) {
	for name, body := range map[string]string{
		"novalidate":     `<form action="/a" novalidate><input required><button id="x">go</button></form>`,
		"formnovalidate": `<form action="/a"><input required><button id="x" formnovalidate>go</button></form>`,
		"form.submit()":  `<form action="/a"><input required></form><b id="x" onclick="document.forms[0].submit()">go</b>`,
		"script moves on": `<form action="/b"><input required oninvalid="location.href='/a'">
			<button id="x">go</button></form>`,
	} {
		t.Run(name, func(t *testing.T) {
			vm, doc, _ := newTestPage(t, body)
			if err := vm.Click(context.Background(), mustFind(t, doc, "#x")); err != nil {
				t.Fatal(err)
			}
			if req := vm.TakeNavigation(); req == nil || !strings.HasSuffix(strings.TrimSuffix(req.URL, "?"), "/a") {
				t.Errorf("navigation = %+v", req)
			}
		})
	}
}

func TestSubmitReportsEveryInvalidField(t *testing.T) {
	vm, doc, console := newTestPage(t, `<form id="f" action="/a" onsubmit="console.log('submit')">
		<input name="a" required oninvalid="console.log('invalid', this.name)"><input name="b" required>
		<input type="radio" name="r" required><input type="radio" name="r"><button>go</button></form>`)
	err := vm.Submit(context.Background(), mustFind(t, doc, "#f"))
	var invalid *ValidationError
	if !errors.As(err, &invalid) || len(invalid.Fields) != 3 {
		t.Fatalf("error = %v", err)
	}
	if got := strings.TrimSpace(console.String()); got != "invalid a" {
		t.Errorf("events = %q", got)
	}
}

func TestValidationAPI(t *testing.T) {
	const body = `<form id="f"><input id="a" name="a" required><input id="h" type="hidden" required></form>`
	tests := []struct {
		name, script, want string
	}{
		{"outside of a range over midnight", `a.setAttribute("type", "time"); a.setAttribute("min", "22:00"); a.setAttribute("max", "06:00"); a.value = "12:00";
			a.validity.rangeUnderflow + "," + a.validity.rangeOverflow`, "true,true"},
		{"validity", `a.validity.valueMissing + "," + a.validity.valid + "," + a.validity.tooLong`, "true,false,false"},
		{"message", `a.validationMessage`, "Please fill out this field."},
		{"set value", `a.value = "x"; a.validity.valid + a.validationMessage`, "true"},
		{"checkValidity fires invalid", `var n = 0; a.addEventListener("invalid", function(){ n++; }); a.checkValidity() + "," + n`, "false,1"},
		{"form checkValidity", `f.checkValidity() + "," + (a.required = false, f.reportValidity())`, "false,true"},
		{"custom message", `a.value = "x"; a.setCustomValidity("taken"); a.validity.customError + "," + a.validationMessage + "," + a.checkValidity()`, "true,taken,false"},
		{"custom message cleared", `a.value = "x"; a.setCustomValidity("taken"); a.setCustomValidity(""); String(a.checkValidity())`, "true"},
		{"willValidate", `a.willValidate + "," + document.getElementById("h").willValidate`, "true,false"},
		{"short value from a script", `a.setAttribute("minlength", "8"); a.value = "x"; String(a.validity.valid)`, "true"},
		{"noValidate", `f.noValidate = true; f.noValidate + "," + f.hasAttribute("novalidate")`, "true,true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm, _, _ := newTestPage(t, body)
			got, err := vm.Eval(`var a = document.getElementById("a"), f = document.getElementById("f");` + tt.script)
			if err != nil || got != tt.want {
				t.Errorf("got %v (%v), want %s", got, err, tt.want)
			}
		})
	}
}
