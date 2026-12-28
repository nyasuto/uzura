package cdp_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEvaluateAwaitsPromise(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": `<b>b</b>`})
	c.call("Page.navigate", map[string]string{"url": site})

	tests := []struct{ expression, want string }{
		{`Promise.resolve({a: [1, null]})`, `{"a":[1,null]}`},
		{`new Promise(r => setTimeout(() => r("late"), 30))`, `late`},
		{`(async () => { for await (const x of [1, 2]) return x; })()`, `1`},
		{`[...(async function* () { yield 1; yield* [2]; })()]`, `[1,2]`},
		{`document.querySelector("b")`, `{}`},
		{`"for await (x) stays as written"`, `for await (x) stays as written`},
	}
	for _, tt := range tests {
		if got := c.evaluate(tt.expression); got != tt.want {
			t.Errorf("%s = %s, want %s", tt.expression, got, tt.want)
		}
	}

	for expression, want := range map[string]string{
		`Promise.reject(new Error("no luck"))`: "no luck",
		`throw new Error("thrown")`:            "thrown",
		`for await (x of`:                      "SyntaxError",
	} {
		result := c.call("Runtime.evaluate", map[string]interface{}{"expression": expression, "awaitPromise": true})
		var r struct {
			ExceptionDetails struct{ Exception struct{ Description string } }
		}
		_ = json.Unmarshal(result, &r)
		if got := r.ExceptionDetails.Exception.Description; !strings.Contains(got, want) {
			t.Errorf("%s: exception = %q", expression, got)
		}
	}
}

// Waiting for one promise must not keep others from using the page, or the
// promise could never be settled by them.
func TestEvaluateWhileAwaiting(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": "", "/next": ""})
	c.call("Page.navigate", map[string]string{"url": site})

	first := c.send("Runtime.evaluate", map[string]interface{}{
		"expression": `new Promise(r => { settle = r; })`, "awaitPromise": true, "returnByValue": true,
	})
	second := c.send("Runtime.evaluate", map[string]interface{}{
		"expression":   `(async () => { while (typeof settle === "undefined") await new Promise(r => setTimeout(r, 5)); settle("done"); })()`,
		"awaitPromise": true,
	})
	got := map[int64]string{}
	for len(got) < 2 {
		var resp rpcResponse
		_ = json.Unmarshal(readRPC(t, c.ctx, c.conn), &resp)
		if resp.ID != 0 {
			got[resp.ID] = string(resp.Result)
		}
	}
	if !strings.Contains(got[int64(first)], "done") || got[int64(second)] == "" {
		t.Errorf("results = %v", got)
	}

	// A promise of a page that is gone fails instead of waiting for ever.
	resp := c.try("Runtime.evaluate", map[string]interface{}{
		"expression": `location.href = "/next"; new Promise(() => {})`, "awaitPromise": true,
	})
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "navigated") {
		t.Errorf("error = %+v", resp.Error)
	}
	c.collect()
	if !c.has("Page.frameNavigated") || c.url() != site+"/next" {
		t.Errorf("the navigation was not reported: %+v", c.events)
	}
}

func TestObjectsOfThePreviousPage(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": `<b id="x">b</b>`})
	c.call("Page.navigate", map[string]string{"url": site})
	handle := func(result json.RawMessage) string {
		var r struct {
			Result, Object struct{ ObjectID string }
		}
		_ = json.Unmarshal(result, &r)
		return r.Result.ObjectID + r.Object.ObjectID
	}
	id := handle(c.call("Runtime.evaluate", map[string]interface{}{"expression": `document.querySelector("b")`}))

	// Moving a handle to another world and back gives the same element.
	var described struct {
		Node struct {
			BackendNodeID int
			LocalName     string
		}
	}
	_ = json.Unmarshal(c.call("DOM.describeNode", map[string]string{"objectId": id}), &described)
	if described.Node.LocalName != "b" {
		t.Fatalf("described node = %+v", described)
	}
	moved := handle(c.call("DOM.resolveNode", map[string]int{"backendNodeId": described.Node.BackendNodeID}))
	getID := map[string]interface{}{"objectId": moved, "functionDeclaration": `function() { return this.id; }`}
	if got := string(c.call("Runtime.callFunctionOn", getID)); !strings.Contains(got, `"value":"x"`) {
		t.Errorf("id of the moved handle = %s", got)
	}

	c.call("Page.navigate", map[string]string{"url": site})
	if resp := c.try("Runtime.callFunctionOn", getID); resp.Error == nil || !strings.Contains(resp.Error.Message, "object not found") {
		t.Errorf("a handle outlived its page: %s %+v", resp.Result, resp.Error)
	}
}
