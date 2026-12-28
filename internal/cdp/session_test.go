package cdp_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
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
