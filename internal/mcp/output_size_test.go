package mcp_test

import (
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateOutputSizes = flag.Bool("update-output-sizes", false, "record the current output sizes instead of comparing with them")

const outputSizeDir = "testdata/output_size"

// outputSizeCalls are the tool calls to measure. reload keeps the age of a held
// page, whose length varies, out of the result of browse.
var outputSizeCalls = []struct {
	page string
	tool string
	args map[string]any
}{
	{"article.html", "browse", map[string]any{"format": "text", "reload": true}},
	{"article.html", "browse", map[string]any{"format": "markdown", "reload": true}},
	{"article.html", "semantic_tree", nil},
	{"article.html", "query", map[string]any{"selector": "a", "attribute": "href"}},

	{"search.html", "browse", map[string]any{"format": "text", "reload": true}},
	{"search.html", "browse", map[string]any{"format": "markdown", "reload": true}},
	{"search.html", "semantic_tree", nil},
	{"search.html", "query", map[string]any{"selector": ".result__title a", "attribute": "href"}},

	{"form.html", "browse", map[string]any{"format": "text", "reload": true}},
	{"form.html", "browse", map[string]any{"format": "markdown", "reload": true}},
	{"form.html", "semantic_tree", nil},
	{"form.html", "query", map[string]any{"selector": "input, select", "attribute": "name"}},

	{"links.html", "browse", map[string]any{"format": "text", "reload": true}},
	{"links.html", "browse", map[string]any{"format": "markdown", "reload": true}},
	{"links.html", "semantic_tree", nil},
	{"links.html", "query", map[string]any{"selector": "section span a", "attribute": "href"}},
	{"links.html", "query", map[string]any{"selector": "relative-time", "attribute": "datetime"}},
	{"links.html", "query", map[string]any{"selector": "section h2 a"}}, // matches nothing
}

// TestOutputSize compares how many bytes the tools return for fixed pages with
// the recorded numbers, so that a change of the output shows in the diff of a
// pull request. Bytes stand in for tokens, which depend on the model.
func TestOutputSize(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess test in short mode")
	}

	ts := httptest.NewServer(http.FileServer(http.Dir(outputSizeDir)))
	t.Cleanup(ts.Close)
	p := startMCP(t)
	p.initialize(t)

	// The definitions are part of what a model reads, in some clients every time.
	list, err := p.sendRequest("tools/list", nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	if list.Error != nil {
		t.Fatalf("tools/list: %v", list.Error)
	}
	var got strings.Builder
	fmt.Fprintf(&got, "tools/list: %d\n", len(list.Result))

	for _, c := range outputSizeCalls {
		args := map[string]any{"url": ts.URL + "/" + c.page}
		for k, v := range c.args {
			args[k] = v
		}
		result := p.callTool(t, c.tool, args)
		if result.IsError {
			t.Fatalf("%s %s: %s", c.page, c.tool, result.Text())
		}
		// The port of the server varies in length.
		text := strings.ReplaceAll(result.Text(), ts.URL, "http://site.example")
		name := c.tool
		if format, ok := c.args["format"]; ok {
			name += fmt.Sprintf(" format=%s", format)
		}
		if selector, ok := c.args["selector"]; ok {
			name += fmt.Sprintf(" selector=%q", selector)
		}
		fmt.Fprintf(&got, "%s %s: %d\n", c.page, name, len(text))
	}

	golden := filepath.Join(outputSizeDir, "sizes.txt")
	if *updateOutputSizes {
		if err = os.WriteFile(golden, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if diff := diffLines(string(want), got.String()); diff != "" {
		t.Errorf("output sizes in bytes differ from %s:\n%sIf that is intended, record them with\n\tgo test ./internal/mcp -run TestOutputSize -update-output-sizes", golden, diff)
	}
}

// diffLines lists the lines that only one of want and got has.
func diffLines(want, got string) string {
	var sb strings.Builder
	list := func(sign, from, other string) {
		for line := range strings.Lines(from) {
			if !strings.Contains("\n"+other, "\n"+line) {
				sb.WriteString(sign + " " + line)
			}
		}
	}
	list("-", want, got)
	list("+", got, want)
	return sb.String()
}
