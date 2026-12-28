package cdp_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

type handle struct{ ObjectID string }

func (c *client) handle(expression string) string {
	c.t.Helper()
	var r struct{ Result handle }
	_ = json.Unmarshal(c.call("Runtime.evaluate", map[string]interface{}{"expression": expression}), &r)
	return r.Result.ObjectID
}

// Looking at a script object can run code of the page. That must neither end
// the server nor block it for good.
func TestObjectsWithHostileGetters(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<b>b</b>`, "/next": `<title>next</title>`})
	c.call("Page.navigate", map[string]string{"url": site})

	thrower := c.handle(`({get _goNode() { throw new Error("gotcha") }})`)
	if resp := c.try("DOM.describeNode", map[string]string{"objectId": thrower}); resp.Error == nil {
		t.Errorf("result = %s", resp.Result)
	}

	// The node throws once its properties are read for the client.
	var described struct{ Node struct{ BackendNodeID int } }
	_ = json.Unmarshal(c.call("DOM.describeNode", map[string]string{"objectId": c.handle(`document.querySelector("b")`)}), &described)
	c.evaluate(`void Object.defineProperty(document.querySelector("b"), "nodeName", {get() { throw new Error("gotcha") }})`)
	if got := string(c.call("DOM.resolveNode", map[string]int{"backendNodeId": described.Node.BackendNodeID})); !strings.Contains(got, `"subtype":"node"`) {
		t.Errorf("result = %s", got)
	}

	endless := c.handle(`({get _goNode() { for (;;) {} }})`)
	id := c.send("DOM.describeNode", map[string]string{"objectId": endless})
	time.Sleep(20 * time.Millisecond)
	c.send("Page.navigate", map[string]string{"url": site + "/next"})
	if resp := c.wait(id); resp.Error == nil {
		t.Errorf("result = %s", resp.Result)
	}
	if got := c.evaluate(`document.title`); got != "next" {
		t.Errorf("title = %s", got)
	}
}

// A script that never ends goes away with its page.
func TestNavigationEndsScripts(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": "", "/next": `<title>next</title>`})
	c.call("Page.navigate", map[string]string{"url": site})
	for _, script := range []string{`for (;;) {}`, `document.addEventListener("x", () => { for (;;) {} }); document.dispatchEvent(new Event("x"))`} {
		id := c.send("Runtime.evaluate", map[string]string{"expression": script})
		time.Sleep(20 * time.Millisecond)
		navigation := c.send("Page.navigate", map[string]string{"url": site + "/next"})
		resp := c.wait(id)
		if resp.Error == nil || !strings.Contains(resp.Error.Message, "navigated") {
			t.Errorf("%s: %s %+v", script, resp.Result, resp.Error)
		}
		_ = navigation
		if got := c.evaluate(`document.title`); got != "next" {
			t.Errorf("title = %s", got)
		}
	}
}

func TestCallFunctionArguments(t *testing.T) {
	c, _ := newClient(t, false, nil)
	for argument, want := range map[string]string{
		`{"value": null}`:                      "null",
		`{"value": [1, null]}`:                 "1,null",
		`{}`:                                   "undefined",
		`{"unserializableValue": "NaN"}`:       "NaN",
		`{"unserializableValue": "-Infinity"}`: "-Infinity",
	} {
		var r struct {
			Result struct{ Value string }
		}
		_ = json.Unmarshal(c.call("Runtime.callFunctionOn", map[string]interface{}{
			"functionDeclaration": `function(x) { return Array.isArray(x) ? x.map(String).join() : String(x) }`,
			"arguments":           []json.RawMessage{json.RawMessage(argument)},
		}), &r)
		if r.Result.Value != want {
			t.Errorf("%s arrives as %s", argument, r.Result.Value)
		}
	}
}

func TestReturnByValue(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": `<b>1</b><b>2</b>`})
	c.call("Page.navigate", map[string]string{"url": site})
	for expression, want := range map[string]string{
		`Array.from(document.querySelectorAll("b"))`:              `{"type":"object","subtype":"array","className":"Array","value":[{},{}],"description":"Array(2)"}`,
		`({el: document.createTextNode("x"), d: document, n: 1})`: `{"type":"object","className":"Object","value":{"el":{},"d":{},"n":1},"description":"Object"}`,
		`0/0`:     `{"type":"number","unserializableValue":"NaN","description":"NaN"}`,
		`-1/0`:    `{"type":"number","unserializableValue":"-Infinity","description":"-Infinity"}`,
		`-0`:      `{"type":"number","unserializableValue":"-0","description":"-0"}`,
		`2n**70n`: `{"type":"bigint","unserializableValue":"1180591620717411303424n","description":"1180591620717411303424n"}`,
		`null`:    `{"type":"object","subtype":"null","value":null}`,
		`false`:   `{"type":"boolean","value":false}`,
		`""`:      `{"type":"string","value":""}`,
	} {
		resp := c.try("Runtime.evaluate", map[string]interface{}{"expression": expression, "returnByValue": true})
		if got := string(resp.Result); got != `{"result":`+want+`}` {
			t.Errorf("%s = %s %+v, want %s", expression, got, resp.Error, want)
		}
	}
}

// The ID of a node must not name another one after a navigation.
func TestNodesOfThePreviousPage(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": `<b>b</b>`, "/next": `<i>i</i>`})
	c.call("Page.navigate", map[string]string{"url": site})
	var r struct {
		Node struct{ BackendNodeID int }
		Root struct{ NodeID int }
	}
	_ = json.Unmarshal(c.call("DOM.describeNode", map[string]string{"objectId": c.handle(`document.querySelector("b")`)}), &r)
	id := r.Node.BackendNodeID
	c.call("DOM.getDocument", nil)
	if got := string(c.call("DOM.describeNode", map[string]int{"backendNodeId": id})); !strings.Contains(got, `"localName":"b"`) {
		t.Errorf("after getDocument, the ID names %s", got)
	}

	c.call("Page.navigate", map[string]string{"url": site + "/next"})
	c.call("DOM.getDocument", map[string]int{"depth": -1})
	for method, params := range map[string]map[string]int{
		"DOM.describeNode": {"backendNodeId": id},
		"DOM.resolveNode":  {"backendNodeId": id},
		"DOM.getOuterHTML": {"nodeId": id},
	} {
		if resp := c.try(method, params); resp.Error == nil || !strings.Contains(resp.Error.Message, "node not found") {
			t.Errorf("%s: %s %+v", method, resp.Result, resp.Error)
		}
	}
}

// Sessions work with their own page, and their events say so.
func TestSessionsAreComplete(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<a href="/next">a</a><script>console.log("hello")</script>`, "/next": ""})
	for name, open := range map[string]func() string{
		"new page": func() string {
			c.call("Target.createTarget", map[string]string{"url": "about:blank"})
			var attached struct{ SessionID string }
			for _, e := range c.events {
				if e.Method == "Target.attachedToTarget" {
					_ = json.Unmarshal(e.Params, &attached)
				}
			}
			return attached.SessionID
		},
		"first page": func() string {
			var info struct{ TargetInfos []struct{ TargetID string } }
			_ = json.Unmarshal(c.call("Target.getTargets", nil), &info)
			var attached struct{ SessionID string }
			_ = json.Unmarshal(c.call("Target.attachToTarget", map[string]interface{}{"targetId": info.TargetInfos[0].TargetID, "flatten": true}), &attached)
			return attached.SessionID
		},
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

// Clients send the parts of a click without waiting in between.
func TestInputIsHandledInOrder(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<b>b</b><script>
		var log = "";
		var b = document.querySelector("b");
		b.addEventListener("mousedown", function() { var end = Date.now() + 5; while (Date.now() < end) {} log += "d"; });
		b.addEventListener("mouseup", function() { log += "u"; });
		b.addEventListener("click", function() { log += "c "; });</script>`})
	c.call("Page.navigate", map[string]string{"url": site})
	var x, y float64
	if _, err := fmt.Sscan(c.evaluate(`(r => r.x + " " + r.y)(b.getBoundingClientRect())`), &x, &y); err != nil {
		t.Fatal(err)
	}
	const clicks = 10
	last := 0
	for range clicks {
		for _, eventType := range []string{"mousePressed", "mouseReleased"} {
			last = c.send("Input.dispatchMouseEvent", map[string]interface{}{"type": eventType, "button": "left", "x": x + 1, "y": y + 1})
		}
	}
	c.wait(last)
	if got := c.evaluate(`log`); got != strings.Repeat("duc ", clicks) {
		t.Errorf("order = %q", got)
	}
}
