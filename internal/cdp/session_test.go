package cdp_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/nyasuto/uzura/internal/cdp"
)

// Sessions work with their own page, and their events say so.
func TestSessionsAreComplete(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<a href="/next">a</a><script>console.log("hello")</script>`, "/next": ""})
	for name, open := range map[string]func() string{
		"new page":   func() string { _, session := c.newPage(); return session },
		"first page": func() string { return c.attach("") },
	} {
		t.Run(name, func(t *testing.T) {
			c.t = t
			c.session = open()
			defer func() { c.session = "" }()
			c.call("Runtime.enable", nil)
			c.call("Network.enable", nil)
			c.call("Page.navigate", map[string]string{"url": site})
			for _, method := range []string{"Runtime.consoleAPICalled", "Network.responseReceived", "Page.frameNavigated"} {
				if !c.has(method) {
					t.Errorf("no %s for the session", method)
				}
			}
			for _, e := range c.events {
				if e.SessionID != c.session {
					t.Errorf("%s has the session %q", e.Method, e.SessionID)
				}
			}
			c.click("a")
			if got := c.url(); got != site+"/next" {
				t.Errorf("URL after a click = %s", got)
			}
		})
	}
}

// A session that enables nothing must not take the events from another one.
func TestAttachingTakesNoEvents(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<script>console.log("hello")</script>`})
	target, first := c.newPage()
	c.session = first
	c.call("Runtime.enable", nil)
	c.call("Network.enable", nil)
	c.session = c.attach(target)
	c.call("Page.enable", nil)
	c.call("Page.navigate", map[string]string{"url": site})
	for _, method := range []string{"Runtime.consoleAPICalled", "Network.responseReceived"} {
		if !slices.ContainsFunc(c.events, func(e clientEvent) bool { return e.Method == method && e.SessionID == first }) {
			t.Errorf("no %s for the first session", method)
		}
	}
}

// Clients that intercept requests continue one once they have seen both events
// about it, so every request needs both.
func TestScriptsAreObservedAndIntercepted(t *testing.T) {
	c, site := newClient(t, true, map[string]string{
		"/":     `<title>start</title><script src="/a.js"></script><script src="/none.js"></script>`,
		"/a.js": `document.title = "a"`,
	})
	c.call("Network.enable", nil)
	c.call("Fetch.enable", nil)
	navigation := c.send("Page.navigate", map[string]string{"url": site})

	type event struct {
		RequestID, NetworkID, LoaderID, Type, ResourceType string
		Request, Response                                  struct {
			URL    string
			Status int
		}
	}
	announced := map[string]event{}
	var log []string
	var scriptID string
	for len(log) < 6 {
		var e clientEvent
		if err := json.Unmarshal(readRPC(t, c.ctx, c.conn), &e); err != nil {
			t.Fatal(err)
		}
		var p event
		_ = json.Unmarshal(e.Params, &p)
		switch e.Method {
		case "Network.requestWillBeSent":
			announced[p.RequestID] = p
		case "Fetch.requestPaused":
			if sent, ok := announced[p.NetworkID]; !ok || sent.Type != p.ResourceType || sent.Request.URL != p.Request.URL {
				t.Errorf("paused %+v, announced %+v", p, sent)
			}
			c.send("Fetch.continueRequest", map[string]string{"requestId": p.RequestID})
		case "Network.responseReceived":
			sent := announced[p.RequestID]
			if document := announced[sent.LoaderID]; document.Type != "Document" {
				t.Errorf("%+v belongs to %+v", sent, document)
			}
			path := strings.TrimPrefix(p.Response.URL, site)
			log = append(log, fmt.Sprintf("%s %s %d", p.Type, path, p.Response.Status))
			if path == "/a.js" {
				scriptID = p.RequestID
			}
		case "Network.loadingFinished":
			log = append(log, "finished "+announced[p.RequestID].Request.URL[len(site):])
		}
	}
	slices.Sort(log)
	want := []string{"Document  200", "Script /a.js 200", "Script /none.js 404", "finished ", "finished /a.js", "finished /none.js"}
	if !slices.Equal(log, want) {
		t.Errorf("events = %q, want %q", log, want)
	}
	c.wait(navigation)
	if got := c.evaluate(`document.title`); got != "a" {
		t.Errorf("title = %s", got)
	}
	if got := string(c.call("Network.getResponseBody", map[string]string{"requestId": scriptID})); !strings.Contains(got, "document.title") {
		t.Errorf("body = %s", got)
	}

	// The bodies of earlier pages are not kept, or they would fill the memory.
	c.call("Fetch.disable", nil)
	c.call("Page.navigate", map[string]string{"url": site + "/a.js"})
	if resp := c.try("Network.getResponseBody", map[string]string{"requestId": scriptID}); resp.Error == nil {
		t.Errorf("after a navigation: %s", resp.Result)
	}
}

// What a page logged while it was loading can be looked at, until it is gone.
func TestConsoleObjects(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<script>console.log({a: {b: 1}}, null, undefined)</script>`, "/next": ""})
	c.call("Runtime.enable", nil)
	c.call("Page.navigate", map[string]string{"url": site})
	var logged struct {
		Args []struct{ Type, Subtype, ObjectID string }
	}
	for _, e := range c.events {
		if e.Method == "Runtime.consoleAPICalled" {
			_ = json.Unmarshal(e.Params, &logged)
		}
	}
	if len(logged.Args) != 3 || logged.Args[1].Subtype != "null" || logged.Args[2].Type != "undefined" {
		t.Fatalf("logged %+v", logged.Args)
	}
	read := map[string]string{"objectId": logged.Args[0].ObjectID, "functionDeclaration": `function() { return this.a.b }`}
	if got := string(c.call("Runtime.callFunctionOn", read)); !strings.Contains(got, `"value":1`) {
		t.Errorf("result = %s", got)
	}
	c.call("Page.navigate", map[string]string{"url": site + "/next"})
	if resp := c.try("Runtime.callFunctionOn", read); resp.Error == nil {
		t.Errorf("after a navigation: %s", resp.Result)
	}
}

// A console message can arrive while its page is still loading. The client may
// look at it right away.
func TestConsoleObjectsDuringLoad(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<b>b</b><script>console.log({a: 1}, document.querySelector("b")); setTimeout(() => {}, 200)</script>`})
	c.call("Runtime.enable", nil)
	navigation := c.send("Page.navigate", map[string]string{"url": site})
	var logged struct{ Args []handle }
	for logged.Args == nil {
		var e clientEvent
		if err := json.Unmarshal(readRPC(t, c.ctx, c.conn), &e); err != nil {
			t.Fatal(err)
		}
		if e.Method == "Runtime.consoleAPICalled" {
			_ = json.Unmarshal(e.Params, &logged)
		}
	}
	read := c.send("Runtime.callFunctionOn", map[string]string{"objectId": logged.Args[0].ObjectID, "functionDeclaration": `function() { return this.a }`})
	describe := c.send("DOM.describeNode", map[string]string{"objectId": logged.Args[1].ObjectID})
	got := map[int64]rpcResponse{}
	for len(got) < 3 {
		var resp rpcResponse
		if err := json.Unmarshal(readRPC(t, c.ctx, c.conn), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.ID != 0 {
			got[resp.ID] = resp
		}
	}
	for id, want := range map[int]string{navigation: `"loaderId"`, read: `"value":1`, describe: `"localName":"b"`} {
		if resp := got[int64(id)]; !strings.Contains(string(resp.Result), want) {
			t.Errorf("%s %+v, want %s", resp.Result, resp.Error, want)
		}
	}
}

// A client that is gone cannot decide about requests, so they go on.
func TestInterceptionEndsWithItsSession(t *testing.T) {
	for name, leave := range map[string]func(c *client, session string){
		"detached": func(c *client, session string) {
			c.call("Target.detachFromTarget", map[string]string{"sessionId": session})
		},
		"disconnected": func(c *client, _ string) { c.conn.Close(websocket.StatusNormalClosure, "") },
	} {
		t.Run(name, func(t *testing.T) {
			site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, "<title>%s</title>", r.URL.Path)
			}))
			defer site.Close()
			s := cdp.NewServer(cdp.WithAddr("127.0.0.1:0"))
			cdp.Setup(s, cdp.SetupOptions{})
			owner := connect(t, s)
			other := &client{t: t, ctx: owner.ctx, conn: dialWS(t, owner.ctx, s.Addr())}
			session := owner.attach("")
			owner.session = session
			owner.call("Fetch.enable", nil)

			// One request is waiting for a decision, and one comes later.
			waiting := other.send("Page.navigate", map[string]string{"url": site.URL + "/1"})
			var e clientEvent
			for e.Method != "Fetch.requestPaused" {
				if err := json.Unmarshal(readRPC(t, owner.ctx, owner.conn), &e); err != nil {
					t.Fatal(err)
				}
			}
			owner.session = ""
			leave(owner, session)
			if resp := other.wait(waiting); strings.Contains(string(resp.Result), "errorText") {
				t.Errorf("waiting request: %s", resp.Result)
			}
			if got := string(other.call("Page.navigate", map[string]string{"url": site.URL + "/2"})); strings.Contains(got, "errorText") {
				t.Errorf("later request: %s", got)
			}
			if got := other.evaluate(`document.title`); got != "/2" {
				t.Errorf("title = %s", got)
			}
		})
	}
}

func TestScriptBodiesAreLimited(t *testing.T) {
	pages := map[string]string{"/": ""}
	for i := range 4 {
		path := fmt.Sprintf("/%d.js", i)
		pages["/"] += "<script src=" + path + "></script>"
		pages[path] = "//" + strings.Repeat("x", 9<<20)
	}
	c, site := newClient(t, true, pages)
	c.conn.SetReadLimit(1 << 30)
	c.call("Network.enable", nil)
	c.call("Page.navigate", map[string]string{"url": site})
	var ids []string
	for _, e := range c.events {
		var p struct{ RequestID, Type string }
		_ = json.Unmarshal(e.Params, &p)
		if e.Method == "Network.responseReceived" && p.Type == "Script" {
			ids = append(ids, p.RequestID)
		}
	}
	kept := 0
	for _, id := range ids {
		if resp := c.try("Network.getResponseBody", map[string]string{"requestId": id}); resp.Error == nil {
			kept++
		}
	}
	if len(ids) != 4 || kept != 2 {
		t.Errorf("kept %d of %d bodies, want 2 of 4", kept, len(ids))
	}
}
