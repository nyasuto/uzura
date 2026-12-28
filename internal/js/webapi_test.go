package js

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// echoClient answers with the request itself, after a delay given in the URL.
func echoClient(ctx context.Context, req *HTTPRequest) (*HTTPResponse, error) {
	switch {
	case strings.Contains(req.URL, "/fail"):
		return nil, errors.New("connection refused")
	case strings.Contains(req.URL, "/hang"):
		<-ctx.Done()
		return nil, ctx.Err()
	case strings.Contains(req.URL, "/slow"):
		time.Sleep(20 * time.Millisecond)
	}
	status := http.StatusOK
	if strings.Contains(req.URL, "/missing") {
		status = http.StatusNotFound
	}
	return &HTTPResponse{
		Status: status, StatusText: http.StatusText(status), URL: req.URL,
		Headers: http.Header{
			"Content-Type": {"application/json"}, "Set-Cookie": {"secret=1"},
			"X-Method": {req.Method}, "X-Type": {req.Headers.Get("Content-Type")}, "X-Mode": {string(req.Credentials)},
			"X-Names": {strings.Join(names(req.Headers), " ")},
		},
		Body: append([]byte{}, req.Body...),
	}, nil
}

func names(h http.Header) []string {
	var out []string
	for _, n := range []string{"Cookie", "Origin", "X-A", "X-B"} {
		if h.Get(n) != "" {
			out = append(out, n)
		}
	}
	return out
}

// evalAsync runs the body of an async function and returns what it returns.
func evalAsync(t *testing.T, vm *VM, body string) interface{} {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := vm.EvalContext(ctx, `var out; (async () => {`+body+`})().then(v => { out = v; }, e => { out = "threw " + e.name + ": " + e.message; }); 0`); err != nil {
		t.Fatal(err)
	}
	if err := vm.RunTimers(ctx, time.Second); err != nil {
		t.Fatal(err)
	}
	v, err := vm.Eval("out")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestWebAPI(t *testing.T) {
	tests := []struct {
		name, script string
		want         interface{}
	}{
		{"get", `const r = await fetch("api?q=日本"); return [r.ok, r.status, r.url, r.headers.get("x-method"), r instanceof Response].join()`,
			"true,200,https://shop.example/items/api?q=%E6%97%A5%E6%9C%AC,GET,true"},
		{"post json", `const r = await fetch("/api", {method: "post", headers: {"Content-Type": "application/json"}, body: JSON.stringify({a: [1, "あ"]})});
			const d = await r.json(); return r.headers.get("X-Method") + r.headers.get("x-type") + d.a[1]`, "POSTapplication/jsonあ"},
		{"http error resolves", `const r = await fetch("/missing"); return r.ok + r.statusText`, "falseNot Found"},
		{"network error rejects", `await fetch("/fail")`, "threw TypeError: Failed to fetch: connection refused"},
		{"bad URL rejects", `await fetch("ftp://x/")`, `threw TypeError: unsupported URL "ftp://x/"`},
		{"get with body", `await fetch("/", {body: "x"})`, "threw TypeError: A GET request cannot have a body"},
		{"urlencoded body", `const r = await fetch("/", {method: "POST", body: new URLSearchParams({a: "1 2", b: "&"})}); return r.headers.get("x-type") + " " + await r.text()`,
			"application/x-www-form-urlencoded;charset=UTF-8 a=1+2&b=%26"},
		{"form data body", `const f = new FormData(document.querySelector("form")); f.append("b", "2");
			const r = await fetch("/", {method: "POST", body: f}); const s = await r.text();
			return [/^multipart\/form-data; boundary=/.test(r.headers.get("x-type")), s.includes('name="a"\r\n\r\nx'), s.includes('name="b"\r\n\r\n2')].join()`, "true,true,true"},
		{"binary body", `const r = await fetch("/", {method: "POST", body: new Uint8Array([1, 2, 3]).subarray(1)}); return new Uint8Array(await r.arrayBuffer()).join()`, "2,3"},
		{"headers", `const h = new Headers([["X-A", " 1 "], ["x-a", "2"]]); h.set("Cookie", "forged=1"); h.append("Origin", "https://bank.example"); h.append("x-b", "3");
			const r = await fetch("/", {headers: h}); return [...h].map(e => e.join("=")).join() + " sent " + r.headers.get("x-names")`,
			"cookie=forged=1,origin=https://bank.example,x-a=1, 2,x-b=3 sent X-A X-B"},
		{"cookies are hidden", `const r = await fetch("/"); return r.headers.has("set-cookie")`, false},
		{"credentials", `const a = await fetch("/"), b = await fetch(new Request("/", {credentials: "omit"})); return a.headers.get("x-mode") + b.headers.get("x-mode")`, "same-originomit"},
		{"body is read once", `const r = await fetch("/", {method: "POST", body: "x"}); const c = r.clone(); await r.text(); return await c.text() + r.bodyUsed + await r.text().catch(e => e.name)`, "xtrueTypeError"},
		{"parallel", `const l = await Promise.all(["/slow1", "/2", "/slow3"].map(u => fetch(u))); return l.map(r => new URL(r.url).pathname).join()`, "/slow1,/2,/slow3"},
		{"render from a timer", `const r = await fetch("/slow"); await new Promise(f => setTimeout(f, 10)); return r.status`, int64(200)},
		{"abort", `const c = new AbortController(); setTimeout(() => c.abort(), 5); await fetch("/hang", {signal: c.signal})`, "threw AbortError: The operation was aborted."},
		{"aborted before", `await fetch("/", {signal: AbortSignal.abort()})`, "threw AbortError: The operation was aborted."},
		{"abort timeout", `await fetch("/hang", {signal: AbortSignal.timeout(5)})`, "threw TimeoutError: The operation timed out."},
		{"response", `const r = Response.json({a: 1}, {status: 201}); return r.status + (await r.json()).a + r.headers.get("content-type")`, "202application/json"},
		{"url", `const u = new URL("../b?x=1#h", "https://u:p@e.com:8443/a/c/"); u.searchParams.append("y", "2 3"); u.hash = ""; return u + " " + u.origin + " " + u.host`,
			"https://u:p@e.com:8443/a/b?x=1&y=2+3 https://e.com:8443 e.com:8443"},
		{"bad url", `new URL("/x")`, "threw TypeError: Invalid URL: /x"},
		{"search params", `const p = new URLSearchParams("?a=1&b=2&a=%E3%81%82+c"); p.delete("b"); return p.getAll("a").join("|") + p.has("b") + p.get("b") + p.size`, "1|あ cfalsenull2"},
		{"pages can replace fetch", `const real = fetch; window.fetch = (...a) => real(...a).then(r => "wrapped " + r.status); return await fetch("/")`, "wrapped 200"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm, _, _ := newTestPage(t, `<form><input name="a" value="x"></form>`)
			vm.SetHTTPClient(echoClient)
			if got := evalAsync(t, vm, tt.script); got != tt.want {
				t.Errorf("got  %v\nwant %v", got, tt.want)
			}
		})
	}
}

func TestXMLHttpRequest(t *testing.T) {
	tests := []struct{ name, script, want string }{
		{"load", `x.onreadystatechange = () => log.push(x.readyState); x.open("POST", "/api"); x.setRequestHeader("X-A", "1"); x.responseType = "json";
			x.onload = e => { log.push(x.status, x.response.k, x.getResponseHeader("X-Names"), e.target === x); }; x.send('{"k":"v"}')`, "1,2,3,4,200,v,X-A,true,end"},
		{"text", `x.addEventListener("load", function () { log.push(this.responseText, this.responseURL); }); x.open("PUT", "/t"); x.send("hi")`, "hi,https://shop.example/t,end"},
		{"error", `x.onerror = () => log.push("error", x.status); x.open("GET", "/fail"); x.send()`, "error,0,end"},
		{"timeout", `x.ontimeout = () => log.push("timeout"); x.timeout = 5; x.open("GET", "/hang"); x.send()`, "timeout,end"},
		{"abort", `x.onabort = () => log.push("abort"); x.onload = () => log.push("load"); x.open("GET", "/slow"); x.send(); x.abort(); log.push(x.readyState)`, "abort,end,0"},
		{"sync", `try { x.open("GET", "/", false) } catch (e) { log.push(e.name) }`, "InvalidAccessError"},
		{"not open", `try { x.send() } catch (e) { log.push(e.name) }`, "InvalidStateError"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm, _, _ := newTestPage(t, "")
			vm.SetHTTPClient(echoClient)
			if _, err := vm.Eval(`var log = [], x = new XMLHttpRequest(); x.onloadend = () => log.push("end"); ` + tt.script); err != nil {
				t.Fatal(err)
			}
			if err := vm.RunTimers(context.Background(), time.Second); err != nil {
				t.Fatal(err)
			}
			if got, _ := vm.Eval(`log.join()`); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// Requests must not keep a page busy for ever, nor outlive it.
func TestRequestLimits(t *testing.T) {
	vm, _, _ := newTestPage(t, "")
	vm.SetHTTPClient(echoClient)
	start := time.Now()
	if _, err := vm.Eval(`var n = 0; setInterval(() => fetch("/poll").then(() => n++), 150)`); err != nil {
		t.Fatal(err)
	}
	if err := vm.RunTimers(context.Background(), 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("a polling page kept the browser busy for %v", d)
	}

	ended := make(chan struct{})
	vm.SetHTTPClient(func(ctx context.Context, _ *HTTPRequest) (*HTTPResponse, error) {
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
	})
	if _, err := vm.Eval(`fetch("/hang"); 0`); err != nil {
		t.Fatal(err)
	}
	vm.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the request outlived the page")
	}
}

func TestStorage(t *testing.T) {
	local := NewStorage()
	open := func(url string) *VM {
		vm, _, _ := newTestPage(t, "")
		vm.SetStorage(local, NewStorage())
		vm.SetURL(url)
		return vm
	}
	tests := []struct {
		name, url, script string
		want              interface{}
	}{
		{"methods", "https://a.example/1", `localStorage.setItem("n", 1); localStorage.setItem("m", "x"); [localStorage.getItem("n"), localStorage.length, localStorage.key(0), localStorage.getItem("none")].join()`, "1,2,n,"},
		{"properties", "https://a.example/2", `localStorage.theme = "dark"; delete localStorage.m; [localStorage.theme, "n" in localStorage, localStorage.m, Object.keys(localStorage)].join()`, "dark,true,,n,theme"},
		{"same origin", "https://a.example/3", `localStorage.getItem("theme")`, "dark"},
		{"other origin", "https://b.example/", `localStorage.length`, int64(0)},
		{"session is separate", "https://a.example/", `sessionStorage.length`, int64(0)},
		{"quota", "https://b.example/", `try { localStorage.x = "x".repeat(6e6); "stored" } catch (e) { e.name + localStorage.length }`, "QuotaExceededError0"},
		{"clear", "https://a.example/", `localStorage.clear(); localStorage.length`, int64(0)},
	}
	for _, tt := range tests {
		if got, err := open(tt.url).Eval(tt.script); err != nil || got != tt.want {
			t.Errorf("%s: got %v (%v), want %v", tt.name, got, err, tt.want)
		}
	}
}

func TestHistory(t *testing.T) {
	vm, _, _ := newTestPage(t, `<a id="top" href="#top">up</a>`)
	if _, err := vm.Eval(`
		var log = [];
		window.onpopstate = e => log.push("pop " + (e.state && e.state.n) + " " + location.pathname);
		window.addEventListener("hashchange", e => log.push("hash " + location.hash));
		history.pushState({n: 1}, "", "/one");
		history.replaceState({n: 11}, "");
		history.pushState({n: 2}, "", "two?x=1");
		log.push(location.href, history.length, history.state.n);
		try { history.pushState(null, "", "https://other.example/") } catch (e) { log.push(e.name) }
		history.back(); history.forward(); history.back(); history.back(); history.back();
	`); err != nil {
		t.Fatal(err)
	}
	if err := vm.RunTimers(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := vm.Eval(`location.hash = "a"; document.getElementById("top").click()`); err != nil {
		t.Fatal(err)
	}
	if err := vm.RunTimers(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	got, _ := vm.Eval(`log.join("; ")`)
	want := "https://shop.example/two?x=1; 3; 2; SecurityError; pop 11 /one; pop 2 /two; pop 11 /one; pop null /items/list; hash #a; hash #top"
	if got != want {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if nav := vm.TakeNavigation(); nav != nil {
		t.Errorf("unexpected navigation to %s", nav.URL)
	}
}
