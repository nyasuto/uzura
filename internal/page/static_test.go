package page

import (
	"context"
	"testing"

	"github.com/nyasuto/uzura/internal/dom"
)

// TestStaticPage operates pages whose code would get in the way if it ran.
// Without scripts, elements do what HTML alone gives them.
func TestStaticPage(t *testing.T) {
	const mark = `document.title = 'ran'`
	srv := serveHTML(map[string]string{
		"/": `<html><head><title>static</title><script>document.title = "ran"</script></head>
			<body onload="` + mark + `" onclick="` + mark + `">
			<a id="link" href="/next" onclick="` + mark + `; return false">next</a>
			<a id="js" href="javascript:` + mark + `">js</a>
			<form action="/next" onsubmit="` + mark + `; return false">
				<input id="text" name="q" oninput="` + mark + `" onchange="` + mark + `">
				<input id="box" type="checkbox" onclick="` + mark + `; return false">
				<button id="send" onclick="return false">send</button>
			</form></body></html>`,
		"/next": `<title>next</title>`,
	})
	defer srv.Close()

	ctx := context.Background()
	click := func(p *Page, el *dom.Element) (bool, error) { return p.Click(ctx, el) }
	submit := func(p *Page, el *dom.Element) (bool, error) { return p.Submit(ctx, el) }
	fill := func(p *Page, el *dom.Element) (bool, error) { return p.Fill(ctx, el, "a") }
	tests := []struct {
		name, sel string
		act       func(*Page, *dom.Element) (bool, error)
		wantURL   string
		wantTitle string
	}{
		{"link", "#link", click, "/next", "next"},
		{"javascript link", "#js", click, "/", "static"},
		{"send button", "#send", click, "/next?q=", "next"},
		{"submit", "#text", submit, "/next?q=", "next"},
		{"fill", "#text", fill, "/", "static"},
		{"checkbox", "#box", click, "/", "static"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := openWith(t, srv.URL+"/", false)
			navigated, err := tt.act(p, find(t, p, tt.sel))
			if err != nil || navigated != (tt.wantURL != "/") {
				t.Errorf("navigated = %v, err = %v", navigated, err)
			}
			if p.URL() != srv.URL+tt.wantURL || p.Document().Title() != tt.wantTitle {
				t.Errorf("at %s %q, want %s %q", p.URL(), p.Document().Title(), tt.wantURL, tt.wantTitle)
			}
			if tt.sel == "#box" && !find(t, p, "#box").HasAttribute("checked") {
				t.Error("checkbox was not checked")
			}
		})
	}
}

// Code of the caller runs on a static page, including the listeners it adds.
func TestStaticPageRunsCallerCode(t *testing.T) {
	srv := serveHTML(map[string]string{
		"/": `<title>static</title><b id="x" onclick="document.title += ' page'">x</b>`,
	})
	defer srv.Close()
	p := openWith(t, srv.URL+"/", false)
	const script = `
		var x = document.getElementById("x");
		x.addEventListener("click", function() { document.title += " listener"; });
		x.click();
		x.onclick = function() { document.title += " property"; };
		x.click();`
	if _, _, err := p.Evaluate(context.Background(), script); err != nil {
		t.Fatal(err)
	}
	if got, want := p.Document().Title(), "static listener listener property"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
}
