package mcp_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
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
	{"article.html", "semantic_tree", map[string]any{}},
	{"article.html", "query", map[string]any{"selector": "a", "attribute": "href"}},

	{"search.html", "browse", map[string]any{"format": "text", "reload": true}},
	{"search.html", "browse", map[string]any{"format": "markdown", "reload": true}},
	{"search.html", "semantic_tree", map[string]any{}},
	{"search.html", "query", map[string]any{"selector": ".result__title a", "attribute": "href"}},

	{"form.html", "browse", map[string]any{"format": "text", "reload": true}},
	{"form.html", "browse", map[string]any{"format": "markdown", "reload": true}},
	{"form.html", "semantic_tree", map[string]any{}},
	{"form.html", "query", map[string]any{"selector": "input, select", "attribute": "name"}},

	{"links.html", "browse", map[string]any{"format": "text", "reload": true}},
	{"links.html", "browse", map[string]any{"format": "markdown", "reload": true}},
	{"links.html", "semantic_tree", map[string]any{}},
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

	outputs := t.ArtifactDir()
	for i, c := range outputSizeCalls {
		// A page that does not exist is no error for the tools.
		if _, err = os.Stat(filepath.Join(outputSizeDir, c.page)); err != nil {
			t.Fatal(err)
		}
		text := callForText(t, p, c.tool, ts.URL+"/"+c.page, c.args)
		// The port of the server varies in length.
		text = strings.ReplaceAll(text, ts.URL, "http://site.example")
		args, _ := json.Marshal(c.args)
		fmt.Fprintf(&got, "%s %s %s: %d\n", c.page, c.tool, args, len(text))
		output := filepath.Join(outputs, fmt.Sprintf("%02d-%s-%s.txt", i, c.page, c.tool))
		if err = os.WriteFile(output, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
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
	if string(want) != got.String() {
		t.Errorf(`output sizes in bytes differ from %s (if no line is listed, in their order or in repeated lines):
%s
To see the outputs, run this before and after the change, with two directories:
	go test ./internal/mcp -run TestOutputSize -count=1 -artifacts -outputdir DIR
If the change is intended, record the sizes:
	go test ./internal/mcp -run TestOutputSize -update-output-sizes`, golden, diffLines(string(want), got.String()))
	}
}

// callForText calls a tool and returns the text of the result. It fails if the
// result has anything else, which would not be measured.
func callForText(t *testing.T, p *mcpProcess, tool, url string, args map[string]any) string {
	t.Helper()
	all := map[string]any{"url": url}
	maps.Copy(all, args)
	params, err := json.Marshal(map[string]any{"name": tool, "arguments": all})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.sendRequest("tools/call", params)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if resp.Error != nil {
		t.Fatalf("%s: %v", tool, resp.Error)
	}
	var result toolCallResult
	dec := json.NewDecoder(bytes.NewReader(resp.Result))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&result); err != nil {
		t.Fatalf("%s returned something that is not measured: %v", tool, err)
	}
	for _, c := range result.Content {
		if c.Type != "text" {
			t.Fatalf("%s returned something that is not measured: content of type %q", tool, c.Type)
		}
	}
	if result.IsError {
		t.Fatalf("%s: %s", tool, result.Text())
	}
	return result.Text()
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
