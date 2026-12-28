package js

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nyasuto/uzura/internal/css"
	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/html"
)

const testURL = "http://shop.test/items/list?page=2"

func newTestPage(t *testing.T, body string) (*VM, *dom.Document, *bytes.Buffer) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<html><body>" + body + "</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	doc.SetQueryEngine(css.NewEngine())
	var console bytes.Buffer
	vm := New(WithWriter(&console))
	BindDocument(vm, doc)
	vm.SetURL(testURL)
	if err := vm.LoadScripts(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	return vm, doc, &console
}

func mustFind(t *testing.T, doc *dom.Document, sel string) *dom.Element {
	t.Helper()
	el, err := doc.QuerySelector(sel)
	if err != nil || el == nil {
		t.Fatalf("no element %q (%v)", sel, err)
	}
	return el
}

func TestClickNavigation(t *testing.T) {
	tests := []struct {
		name, body, wantURL, wantBody string // wantURL "" = stays on the page
	}{
		{"relative link", `<a id="x" href="../buy">b</a>`, "http://shop.test/buy", ""},
		{"child of link", `<a href="/a"><b id="x">b</b></a>`, "http://shop.test/a", ""},
		{"japanese query", `<a id="x" href="/s?q=赤い りんご">b</a>`, "http://shop.test/s?q=%E8%B5%A4%E3%81%84%20%E3%82%8A%E3%82%93%E3%81%94", ""},
		{"fragment only", `<a id="x" href="#top">b</a>`, "", ""},
		{"javascript link", `<a id="x" href="javascript:void(0)">b</a>`, "", ""},
		{"mail link", `<a id="x" href="mailto:a@example.com">b</a>`, "", ""},
		{"canceled by listener", `<a id="x" href="/a">b</a><script>document.getElementById("x").addEventListener("click", function(e){ e.preventDefault(); })</script>`, "", ""},
		{"canceled by attribute", `<a id="x" href="/a" onclick="return false">b</a>`, "", ""},
		{"canceled by property", `<a id="x" href="/a">b</a><script>document.getElementById("x").onclick = function(){ return false; }</script>`, "", ""},
		{"script location", `<button id="x" type="button" onclick="location.href='/z'">b</button>`, "http://shop.test/z", ""},
		{"window.location", `<b id="x" onclick="window.location='/w'">b</b>`, "http://shop.test/w", ""},
		{"get form replaces query", `<form action="/s?old=1"><input name="q" value="a b&c"><button id="x">go</button></form>`, "http://shop.test/s?q=a+b%26c", ""},
		{"empty action", `<form method="post"><input name="q" value="1"><input id="x" type="submit"></form>`, testURL, "q=1"},
		{"submitter value and formaction", `<form method="post" action="/a"><button name="act" value="no">n</button><button id="x" name="act" value="yes" formaction="/b">y</button></form>`, "http://shop.test/b", "act=yes"},
		{"controls outside the form", `<form id="f" method="post" action="/a"></form><input form="f" name="q" value="1"><button id="x" form="f">y</button>`, "http://shop.test/a", "q=1"},
		{"successful controls", `<form method="post" action="/a">
			<input name="z" value="first"><input value="nameless"><input name="off" value="1" disabled>
			<fieldset disabled><input name="inset" value="1"></fieldset>
			<input type="checkbox" name="c1"><input type="checkbox" name="c2" checked><input type="checkbox" name="c3" value="v" checked>
			<select name="s"><option value="1">one<option selected>two  words</select>
			<select name="d"><option disabled>pick<option value="first-enabled">x</select>
			<select name="m" multiple><option selected>a<option selected>b</select>
			<textarea name="t">
line1
line2</textarea>
			<button id="x">go</button></form>`,
			"http://shop.test/a", "z=first&c2=on&c3=v&s=two+words&d=first-enabled&m=a&m=b&t=line1%0D%0Aline2"},
		{"option without a value submits its whole text", `<form method="post" action="/a"><select name="s"><option label="short">` + strings.Repeat("long ", 30) + `<i aria-hidden="true">end</i></select><button id="x">go</button></form>`,
			"http://shop.test/a", "s=" + strings.Repeat("long+", 30) + "end"},
		{"submit canceled", `<form id="f" action="/a"><button id="x">go</button></form><script>document.getElementById("f").addEventListener("submit", function(e){ e.preventDefault(); })</script>`, "", ""},
		{"onsubmit canceled", `<form action="/a" onsubmit="return false"><button id="x">go</button></form>`, "", ""},
		{"plain button", `<form action="/a"><button id="x" type="button">go</button></form>`, "", ""},
		{"dialog form", `<form action="/a" method="dialog"><button id="x">go</button></form>`, "", ""},
		{"form.submit() skips the event", `<form id="f" action="/a" onsubmit="return false"></form><b id="x" onclick="document.forms[0].submit()">go</b>`, "http://shop.test/a", ""},
		{"value changed on submit", `<form method="post" action="/a" onsubmit="document.getElementById('h').value='set'"><input id="h" type="hidden" name="h"><button id="x">go</button></form>`, "http://shop.test/a", "h=set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm, doc, console := newTestPage(t, tt.body)
			if err := vm.Click(context.Background(), mustFind(t, doc, "#x")); err != nil {
				t.Fatal(err)
			}
			nav := vm.TakeNavigation()
			if nav == nil {
				nav = &Navigation{}
			}
			if nav.URL != tt.wantURL || string(nav.Body) != tt.wantBody {
				t.Errorf("navigation = %s %q\nwant %s %q\nconsole: %s", nav.URL, nav.Body, tt.wantURL, tt.wantBody, console)
			}
		})
	}
}

func TestClickToggles(t *testing.T) {
	const radios = `<input type="radio" id="a" name="r" checked><input type="radio" id="b" name="r"><input type="radio" id="c" name="other" checked>`
	tests := []struct {
		name, body, click, checked string
	}{
		{"checkbox on", `<input type="checkbox" id="a">`, "#a", "a"},
		{"checkbox off", `<input type="checkbox" id="a" checked>`, "#a", ""},
		{"checkbox canceled", `<input type="checkbox" id="a" onclick="return false">`, "#a", ""},
		{"label for", `<input type="checkbox" id="a"><label for="a" id="l">x</label>`, "#l", "a"},
		{"label around", `<label id="l">x<input type="checkbox" id="a"></label>`, "#l", "a"},
		{"input in label", `<label>x<input type="checkbox" id="a"></label>`, "#a", "a"},
		{"radio", radios, "#b", "b c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm, doc, _ := newTestPage(t, tt.body)
			if err := vm.Click(context.Background(), mustFind(t, doc, tt.click)); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, el := range doc.GetElementsByTagName("input") {
				if el.HasAttribute("checked") {
					got = append(got, el.Id())
				}
			}
			if strings.Join(got, " ") != tt.checked {
				t.Errorf("checked = %v, want %q", got, tt.checked)
			}
		})
	}
}

func TestDisabledButton(t *testing.T) {
	vm, doc, _ := newTestPage(t, `<form action="/a"><button id="x" disabled>go</button></form>`)
	for name, act := range map[string]func(context.Context, *dom.Element) error{"click": vm.Click, "submit": vm.Submit} {
		if err := act(context.Background(), mustFind(t, doc, "#x")); !errors.Is(err, ErrDisabled) {
			t.Errorf("%s: err = %v, want ErrDisabled", name, err)
		}
	}
	if nav := vm.TakeNavigation(); nav != nil {
		t.Errorf("unexpected navigation to %s", nav.URL)
	}
}

func TestFillSelect(t *testing.T) {
	vm, doc, _ := newTestPage(t, `<form action="/a"><select id="s" name="s"><option value="1">one<option value="2">two</select></form>`)
	ctx, sel := context.Background(), mustFind(t, doc, "#s")
	if err := vm.Fill(ctx, sel, "3"); !errors.Is(err, ErrNoOption) {
		t.Errorf("unknown option: err = %v, want ErrNoOption", err)
	}
	if err := vm.Fill(ctx, sel, "2"); err != nil {
		t.Fatal(err)
	}
	if err := vm.Submit(ctx, sel); err != nil {
		t.Fatal(err)
	}
	if nav := vm.TakeNavigation(); nav == nil || nav.URL != "http://shop.test/a?s=2" {
		t.Errorf("navigation = %+v", nav)
	}
}

func TestMultipartForm(t *testing.T) {
	vm, doc, _ := newTestPage(t, `<form id="f" method="post" enctype="multipart/form-data" action="/a"><input name="品名" value="りんご"><input type="file" name="up"></form>`)
	if err := vm.Submit(context.Background(), mustFind(t, doc, "#f")); err != nil {
		t.Fatal(err)
	}
	nav := vm.TakeNavigation()
	if nav == nil || !strings.HasPrefix(nav.ContentType, "multipart/form-data; boundary=") {
		t.Fatalf("navigation = %+v", nav)
	}
	for _, want := range []string{`name="品名"`, "りんご", `name="up"; filename=""`} {
		if !strings.Contains(string(nav.Body), want) {
			t.Errorf("body lacks %q:\n%s", want, nav.Body)
		}
	}
}

func TestFillOnlyFields(t *testing.T) {
	tests := []struct {
		body string
		want error
	}{
		{`<input>`, nil},
		{`<input type="date">`, nil},
		{`<textarea></textarea>`, nil},
		{`<select><option>new</option></select>`, nil},
		{`<input type="checkbox" value="old">`, ErrNotFillable},
		{`<input type="radio" value="old">`, ErrNotFillable},
		{`<input type="file" value="old">`, ErrNotFillable},
		{`<input type="submit" value="old">`, ErrNotFillable},
		{`<input type="image" value="old">`, ErrNotFillable},
		{`<input type="reset" value="old">`, ErrNotFillable},
		{`<input type="button" value="old">`, ErrNotFillable},
		{`<button value="old">b</button>`, ErrNotFillable},
		{`<p>text</p>`, ErrNotFillable},
	}
	for _, tt := range tests {
		t.Run(tt.body, func(t *testing.T) {
			vm, doc, _ := newTestPage(t, tt.body)
			el := mustFind(t, doc, "body > *")
			if err := vm.Fill(context.Background(), el, "new"); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if tt.want != nil && el.GetAttribute("value") == "new" {
				t.Error("the value changed all the same")
			}
		})
	}
}
