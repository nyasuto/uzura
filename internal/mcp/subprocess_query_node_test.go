package mcp_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestSubprocess_QueryNode goes from the semantic tree to an attribute without
// a CSS selector.
func TestSubprocess_QueryNode(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<p><a href="/a">A</a><a href="/b" title="tip &lt;b&gt;">
			B <b>bold</b></a></p><pre>x
  y</pre><pre><code>if z:
    w</code></pre><script>// one
two()</script><i class="icon"><b aria-hidden="true">12k</b></i>
<input type="checkbox" checked><input type="checkbox"><div id="old"><button>go</button></div>`)
	}))
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	pageID := strings.TrimPrefix(p.callTool(t, "browse", map[string]any{"url": ts.URL}).Content[0].Text, "page_id: ")
	query := func(args map[string]any) *toolCallResult {
		args["page_id"] = pageID
		return p.callTool(t, "query", args)
	}

	if result := query(map[string]any{"selector": "node:1"}); !result.IsError || !strings.Contains(result.Text(), "run semantic_tree first") {
		t.Errorf("node before semantic_tree: %+v", result)
	}

	tree := p.callTool(t, "semantic_tree", map[string]any{"page_id": pageID}).Text()
	id := regexp.MustCompile(`\[link#(\d+)\] B bold`).FindStringSubmatch(tree)
	if id == nil {
		t.Fatalf("no link in the tree:\n%s", tree)
	}
	node := "node:" + id[1]

	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"node", map[string]any{"selector": node, "attribute": "title"},
			`{"total":1,"returned":1,"offset":0,"results":[{"text":"B bold","value":"tip <b>"}]}`},
		{"node with html", map[string]any{"selector": node, "html": true},
			`{"total":1,"returned":1,"offset":0,"results":[{"text":"B bold","outerHTML":"<a href=\"/b\" title=\"tip <b>\">\n\t\t\tB <b>bold</b></a>"}]}`},
		{"css has no html unless asked for", map[string]any{"selector": "a", "limit": 1},
			`{"total":2,"returned":1,"offset":0,"results":[{"text":"A"}]}`},
		{"code keeps its lines", map[string]any{"selector": "pre code, script"},
			`{"total":2,"returned":2,"offset":0,"results":[{"text":"if z:\n    w"},{"text":"// one\ntwo()"}]}`},
		{"hidden text if there is no other", map[string]any{"selector": ".icon"},
			`{"total":1,"returned":1,"offset":0,"results":[{"text":"12k"}]}`},
		{"attribute without a value", map[string]any{"selector": "input", "attribute": "checked"},
			`{"total":2,"returned":2,"offset":0,"results":[{"text":"","value":""},{"text":""}]}`},
		{"root element", map[string]any{"selector": "html", "attribute": "lang", "limit": 1, "offset": 1},
			`{"total":1,"returned":0,"offset":1,"results":[]}`},
		{"largest limit", map[string]any{"selector": "a", "limit": math.MaxInt, "offset": 2},
			`{"total":2,"returned":0,"offset":2,"results":[]}`},
		{"nothing", map[string]any{"selector": "p > b"},
			"{\"total\":0,\"returned\":0,\"offset\":0,\"results\":[],\"hint\":\"matches of each part alone: `p` 1, `b` 2 (such as `body > p > a > b`)\"}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := query(tt.args).Text()
			if !json.Valid([]byte(got)) || got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}

	t.Run("invalid selector", func(t *testing.T) {
		if result := query(map[string]any{"selector": "p["}); !result.IsError || !strings.HasPrefix(result.Text(), "selector error: ") {
			t.Errorf("got %+v", result)
		}
	})
	t.Run("node that a script replaced", func(t *testing.T) {
		id := regexp.MustCompile(`\[button#(\d+)\] go`).FindStringSubmatch(tree)
		if id == nil {
			t.Fatalf("no button in the tree:\n%s", tree)
		}
		p.callTool(t, "evaluate", map[string]any{"page_id": pageID, "script": `document.getElementById("old").innerHTML = "<button>sold out</button>"`})
		if result := query(map[string]any{"selector": "node:" + id[1]}); !result.IsError || !strings.Contains(result.Text(), "no longer on the page") {
			t.Errorf("got %+v", result)
		}
	})
}
