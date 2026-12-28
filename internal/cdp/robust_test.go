package cdp_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyasuto/uzura/internal/cdp"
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
func TestHostileObjects(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<b>b</b>`, "/next": `<title>next</title>`})
	c.call("Page.navigate", map[string]string{"url": site})

	forged := c.handle(`({nodeType: 1, get _goNode() { throw new Error("gotcha") }})`)
	if resp := c.try("DOM.describeNode", map[string]string{"objectId": forged}); resp.Error == nil {
		t.Errorf("result = %s", resp.Result)
	}

	var described struct{ Node struct{ BackendNodeID int } }
	_ = json.Unmarshal(c.call("DOM.describeNode", map[string]string{"objectId": c.handle(`document.querySelector("b")`)}), &described)
	c.evaluate(`void Object.defineProperty(document.querySelector("b"), "nodeName", {get() { throw new Error("gotcha") }})`)
	if got := string(c.call("DOM.resolveNode", map[string]int{"backendNodeId": described.Node.BackendNodeID})); !strings.Contains(got, `"subtype":"node"`) {
		t.Errorf("result = %s", got)
	}

	id := c.send("Runtime.evaluate", map[string]interface{}{"expression": `({get x() { for (;;) {} }})`, "returnByValue": true})
	time.Sleep(20 * time.Millisecond)
	c.send("Page.navigate", map[string]string{"url": site + "/next"})
	if resp := c.wait(id); resp.Error == nil {
		t.Errorf("result = %s", resp.Result)
	}
	if got := c.evaluate(`document.title`); got != "next" {
		t.Errorf("title = %s", got)
	}
}

// Exporting these from the engine would overflow the stack, which ends the
// process.
func TestObjectsWithCycles(t *testing.T) {
	c, site := newClient(t, true, map[string]string{"/": `<b>b</b>`})
	c.call("Page.navigate", map[string]string{"url": site})
	c.call("Runtime.enable", nil)
	for script, want := range map[string]string{
		`document.body`:             `"subtype":"node"`,
		`var a = {}; a.a = a; a`:    `"className":"Object"`,
		`var b = []; b[0] = b; b`:   `"description":"Array(1)"`,
		`null`:                      `"subtype":"null"`,
		`Symbol("s")`:               `"description":"Symbol(s)"`,
		`Promise.resolve(document)`: `"objectId"`,
	} {
		c.call("Runtime.evaluate", map[string]string{"expression": "console.log(eval(`" + script + "`))"})
		if len(c.events) != 1 || !strings.Contains(string(c.events[0].Params), want) {
			t.Errorf("console.log of %s: %+v", script, c.events)
		}
		if strings.HasPrefix(script, "Promise") {
			want = `"subtype":"node"`
		}
		got := string(c.call("Runtime.evaluate", map[string]interface{}{"expression": script, "awaitPromise": true}))
		if !strings.Contains(got, want) {
			t.Errorf("%s = %s", script, got)
		}
	}
}

// Nothing interrupts a function of the engine itself. It keeps the VM of its
// document busy, but not the page.
func TestNavigationLeavesBusyVMBehind(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": "", "/next": `<title>next</title>`})
	c.call("Page.navigate", map[string]string{"url": site})
	// About a second, so that the test does not leave it running for ever.
	c.send("Runtime.evaluate", map[string]string{"expression": `/(?=a)^(a+)+$/.test("a".repeat(60) + "b")`})
	waiting := c.send("DOM.getDocument", nil)
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	c.call("Page.navigate", map[string]string{"url": site + "/next"})
	if got := c.evaluate(`document.title`); got != "next" {
		t.Errorf("title = %s", got)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
	_ = waiting
}

// Scripts change the document while other requests read it.
func TestDocumentIsReadExclusively(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": `<div></div>`})
	c.call("Page.navigate", map[string]string{"url": site})
	last := 0
	for range 20 {
		c.send("Runtime.evaluate", map[string]string{"expression": `for (var i = 0; i < 200; i++) {
			var el = document.createElement("i"); el.setAttribute("a", i);
			document.querySelector("div").appendChild(el); if (i % 2) document.querySelector("div").removeChild(el); }`})
		c.send("DOM.getDocument", map[string]int{"depth": -1})
		last = c.send("Page.getFrameTree", nil)
	}
	c.wait(last)
	c.evaluate(`1`)
}

func TestPanicCostsOneRequest(t *testing.T) {
	s := cdp.NewServer(cdp.WithAddr("127.0.0.1:0"))
	cdp.Setup(s, cdp.SetupOptions{})
	s.Handle("Test.panic", func(json.RawMessage) (json.RawMessage, error) { panic("gotcha") })
	c := connect(t, s)
	if resp := c.try("Test.panic", nil); resp.Error == nil || resp.Error.Code != -32603 {
		t.Errorf("%s %+v", resp.Result, resp.Error)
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
		if resp.Error == nil || resp.Error.Message != "Inspected target navigated or closed" {
			t.Errorf("%s: %s %+v", script, resp.Result, resp.Error)
		}
		_ = navigation
		if got := c.evaluate(`document.title`); got != "next" {
			t.Errorf("title = %s", got)
		}
	}
}

// So does closing the page.
func TestClosingEndsScripts(t *testing.T) {
	c, _ := newClient(t, false, nil)
	target, session := c.newPage()
	c.session = session
	id := c.send("Runtime.evaluate", map[string]string{"expression": `for (;;) {}`})
	time.Sleep(20 * time.Millisecond)
	c.session = ""
	c.send("Target.closeTarget", map[string]string{"targetId": target})
	if resp := c.wait(id); resp.Error == nil || resp.Error.Message != "Inspected target navigated or closed" {
		t.Errorf("%s %+v", resp.Result, resp.Error)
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
		`({nodeType: 1, nodeName: "B"})`:                          `{"type":"object","className":"Object","value":{"nodeType":1,"nodeName":"B"},"description":"Object"}`,
		`0/0`:                                                     `{"type":"number","unserializableValue":"NaN","description":"NaN"}`,
		`-1/0`:                                                    `{"type":"number","unserializableValue":"-Infinity","description":"-Infinity"}`,
		`-0`:                                                      `{"type":"number","unserializableValue":"-0","description":"-0"}`,
		`2n**70n`:                                                 `{"type":"bigint","unserializableValue":"1180591620717411303424n","description":"1180591620717411303424n"}`,
		`null`:                                                    `{"type":"object","subtype":"null","value":null}`,
		`false`:                                                   `{"type":"boolean","value":false}`,
		`""`:                                                      `{"type":"string","value":""}`,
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
	if resp := c.try("DOM.describeNode", map[string]int{"backendNodeId": id}); resp.Error == nil {
		t.Errorf("before getDocument, the ID names %s", resp.Result)
	}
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
