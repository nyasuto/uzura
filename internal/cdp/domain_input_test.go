package cdp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nyasuto/uzura/internal/cdp"
)

// client talks to a server set up like the real one.
type client struct {
	t      *testing.T
	ctx    context.Context
	conn   *websocket.Conn
	nextID int
	events []clientEvent // events since the last call to call
}

type clientEvent struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func newClient(t *testing.T, scripts bool, pages map[string]string) (c *client, siteURL string) {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(site.Close)

	s := cdp.NewServer(cdp.WithAddr("127.0.0.1:0"))
	cdp.Setup(s, cdp.SetupOptions{EnableScripts: scripts})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	conn := dialWS(t, ctx, s.Addr())
	t.Cleanup(func() { conn.Close(websocket.StatusNormalClosure, "") })
	return &client{t: t, ctx: ctx, conn: conn}, site.URL
}

func (c *client) send(method string, params interface{}) int {
	c.t.Helper()
	c.nextID++
	sendRPC(c.t, c.ctx, c.conn, map[string]interface{}{"id": c.nextID, "method": method, "params": params})
	return c.nextID
}

// wait reads until the response to id arrives and collects the events.
func (c *client) wait(id int) rpcResponse {
	c.t.Helper()
	for {
		data := readRPC(c.t, c.ctx, c.conn)
		var resp rpcResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			c.t.Fatal(err)
		}
		if resp.ID == int64(id) {
			return resp
		}
		if resp.ID == 0 {
			var evt clientEvent
			_ = json.Unmarshal(data, &evt)
			c.events = append(c.events, evt)
		}
	}
}

// call sends a request and returns its result. Events that follow the
// response are collected by a request that has no effect.
func (c *client) call(method string, params interface{}) json.RawMessage {
	c.t.Helper()
	resp := c.try(method, params)
	if resp.Error != nil {
		c.t.Fatalf("%s: %s", method, resp.Error.Message)
	}
	return resp.Result
}

func (c *client) try(method string, params interface{}) rpcResponse {
	c.t.Helper()
	c.events = nil
	resp := c.wait(c.send(method, params))
	if resp.Error == nil && method != "Runtime.enable" {
		// The last event of a navigation tells that all have arrived.
		c.collect()
	}
	return resp
}

func (c *client) collect() {
	c.t.Helper()
	c.wait(c.send("Page.enable", nil))
	for c.has("Page.lifecycleEvent") && !c.has("Page.frameStoppedLoading") {
		var evt clientEvent
		_ = json.Unmarshal(readRPC(c.t, c.ctx, c.conn), &evt)
		c.events = append(c.events, evt)
	}
}

func (c *client) has(method string) bool {
	for _, e := range c.events {
		if e.Method == method {
			return true
		}
	}
	return false
}

func (c *client) evaluate(expression string) string {
	c.t.Helper()
	var r struct {
		Result struct{ Value json.RawMessage }
	}
	_ = json.Unmarshal(c.call("Runtime.evaluate", map[string]interface{}{
		"expression": expression, "returnByValue": true, "awaitPromise": true,
	}), &r)
	return strings.Trim(string(r.Result.Value), `"`)
}

func (c *client) url() string {
	c.t.Helper()
	var r struct {
		FrameTree struct{ Frame struct{ URL string } }
	}
	_ = json.Unmarshal(c.call("Page.getFrameTree", nil), &r)
	return r.FrameTree.Frame.URL
}

// press sends one mouse event to the box of the element.
func (c *client) mouse(eventType, button, selector string) rpcResponse {
	c.t.Helper()
	var x, y float64
	at := c.evaluate(`(r => r.x + " " + r.y)(document.querySelector("` + selector + `").getBoundingClientRect())`)
	if _, err := fmt.Sscan(at, &x, &y); err != nil {
		c.t.Fatalf("position of %s: %q", selector, at)
	}
	return c.try("Input.dispatchMouseEvent", map[string]interface{}{"type": eventType, "button": button, "x": x + 1, "y": y + 1})
}

func (c *client) click(selector string) {
	c.t.Helper()
	for _, eventType := range []string{"mousePressed", "mouseReleased"} {
		if resp := c.mouse(eventType, "left", selector); resp.Error != nil {
			c.t.Fatalf("%s %s: %s", eventType, selector, resp.Error.Message)
		}
	}
}

func TestClickNavigates(t *testing.T) {
	pages := map[string]string{
		"/":  `<a href="/a">a</a>`,
		"/a": `<title>A</title><form action="/b"><input required><button>go</button></form><button id="off" disabled>x</button>`,
		"/b": `<title>B</title>`,
	}
	c, site := newClient(t, false, pages)
	c.call("Page.addScriptToEvaluateOnNewDocument", map[string]string{"source": "", "worldName": "util"})
	c.call("Page.navigate", map[string]string{"url": site})
	loaders := map[string]bool{c.loader(): true}

	c.click("a")
	if got := c.url(); got != site+"/a" {
		t.Fatalf("URL after the click = %s", got)
	}

	c.click("button") // the required field is empty
	c.click("#off")
	if got := c.url(); got != site+"/a" {
		t.Fatalf("URL after clicks without effect = %s", got)
	}

	c.evaluate(`document.querySelector("input").value = "x"`)
	c.mouse("mousePressed", "left", "button")
	if resp := c.mouse("mouseReleased", "left", "button"); resp.Error != nil {
		t.Fatal(resp.Error.Message)
	}
	if got := c.countContexts(); got != 2 || !c.has("Runtime.executionContextsCleared") {
		t.Errorf("%d contexts announced, events %+v", got, c.events)
	}
	loaders[c.loader()] = true
	if len(loaders) != 2 {
		t.Errorf("the navigations share a loader: %v", loaders)
	}
	if got := c.evaluate(`document.title`); got != "B" {
		t.Errorf("title = %s", got)
	}
}

func (c *client) loader() string {
	for _, e := range c.events {
		if e.Method == "Page.lifecycleEvent" {
			var p struct{ LoaderID string }
			_ = json.Unmarshal(e.Params, &p)
			return p.LoaderID
		}
	}
	c.t.Fatal("no navigation")
	return ""
}

func (c *client) countContexts() (n int) {
	for _, e := range c.events {
		if e.Method == "Runtime.executionContextCreated" {
			n++
		}
	}
	return n
}

func TestMouseWithoutEffect(t *testing.T) {
	c, site := newClient(t, false, map[string]string{"/": `<a href="/a">a</a><b>b</b>`, "/a": ""})
	c.call("Page.navigate", map[string]string{"url": site + "/"})

	c.mouse("mouseMoved", "none", "a")
	c.mouse("mousePressed", "right", "a")
	c.mouse("mouseReleased", "right", "a")
	c.mouse("mousePressed", "left", "b") // dragged from b to a
	c.mouse("mouseReleased", "left", "a")
	if got := c.url(); got != site+"/" {
		t.Errorf("URL = %s", got)
	}

	resp := c.try("Input.dispatchMouseEvent", map[string]interface{}{"type": "mousePressed", "button": "left", "x": 900, "y": 600})
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "no element at (900, 600)") {
		t.Errorf("error = %+v", resp.Error)
	}
}

func TestClickRunsPageScripts(t *testing.T) {
	c, site := newClient(t, true, map[string]string{
		"/": `<b>b</b><p></p><script>
			["mousedown", "mouseup", "click"].forEach(function(type) {
				document.querySelector("b").addEventListener(type, function() { document.querySelector("p").textContent += type + " "; });
			});
			document.querySelector("p").addEventListener("click", function() {
				setTimeout(function() { location.href = "/later"; }, 20);
			});</script>`,
		"/later": `<title>Later</title>`,
	})
	c.call("Page.navigate", map[string]string{"url": site})
	c.click("b")
	if got := c.evaluate(`document.querySelector("p").textContent`); got != "mousedown mouseup click " {
		t.Errorf("events = %q", got)
	}
	c.click("p")
	if got := c.url(); got != site+"/later" {
		t.Errorf("URL = %s", got)
	}
}
