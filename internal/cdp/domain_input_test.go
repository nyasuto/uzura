package cdp_test

import (
	"encoding/json"
	"strings"
	"testing"
)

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
