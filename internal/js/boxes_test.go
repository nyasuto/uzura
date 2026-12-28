package js

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nyasuto/uzura/internal/css"
	"github.com/nyasuto/uzura/internal/html"
)

func newBoxedVM(t *testing.T, body string) *VM {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<html><body>" + body + "</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	doc.SetQueryEngine(css.NewEngine())
	vm := New(WithBoxes())
	BindDocument(vm, doc)
	return vm
}

func TestBoxesLeadBackToTheElement(t *testing.T) {
	vm := newBoxedVM(t, `<a id="a">a</a><div id="d"><b id="b">b</b></div>`)
	for _, id := range []string{"a", "b", "d", "a"} {
		v, err := vm.Eval(`var r = document.getElementById("` + id + `").getBoundingClientRect();
			var hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
			[r.x + 1, r.y + 1, hit.id].join()`)
		if err != nil {
			t.Fatal(err)
		}
		var x, y float64
		var hit string
		if _, err := fmt.Sscanf(strings.ReplaceAll(v.(string), ",", " "), "%g %g %s", &x, &y, &hit); err != nil {
			t.Fatalf("%v: %v", v, err)
		}
		if el := vm.ElementAt(x, y); hit != id || el == nil || el.Id() != id {
			t.Errorf("%s: elementFromPoint = %s, ElementAt = %v", id, hit, el)
		}
	}
	for _, p := range [][2]float64{{-1, 0}, {0, 720}, {1279, 719}} {
		if el := vm.ElementAt(p[0], p[1]); el != nil {
			t.Errorf("element at %v: %v", p, el)
		}
	}
}

// A page with more elements than places still gets a valid box for each.
func TestBoxesAreReused(t *testing.T) {
	vm := newBoxedVM(t, `<i id="first"></i>`+strings.Repeat("<b></b>", boxCount+10))
	got, err := vm.Eval(`
		function at(el) { var r = el.getBoundingClientRect(); return document.elementFromPoint(r.x, r.y); }
		var first = document.getElementById("first"), ok = at(first) === first;
		document.querySelectorAll("b").forEach(function(el) { ok = ok && at(el) === el; });
		ok && at(first) === first`)
	if err != nil || got != true {
		t.Errorf("got %v (%v)", got, err)
	}
}

func TestBoxesMembers(t *testing.T) {
	const body = `<div id="d"><p id="p" hidden><b id="b"></b></p><input id="i" type="hidden">
		<label id="l"><input id="c"></label><svg id="s"><path id="path"></path></svg><u id="u" style="display: none"></u></div>`
	tests := []struct{ script, want string }{
		{`get("b").getClientRects().length + "," + get("i").getClientRects().length + "," + get("u").getClientRects().length`, "0,0,0"},
		{`get("d").getClientRects().length`, "1"},
		{`document.createElement("b").getClientRects().length`, "0"},
		{`document.documentElement.clientWidth + "x" + document.documentElement.clientHeight`, "1280x720"},
		{`get("d") instanceof HTMLElement && get("d") instanceof Element && get("d") instanceof Node`, "true"},
		{`get("d") instanceof HTMLLabelElement || get("d") instanceof SVGElement`, "false"},
		{`get("l") instanceof HTMLLabelElement && get("l").control === get("c")`, "true"},
		{`get("path") instanceof SVGElement && !(get("path") instanceof HTMLElement) && get("path").ownerSVGElement === get("s")`, "true"},
		{`document instanceof Document && document.querySelectorAll("b") instanceof NodeList`, "true"},
		{`[...document.querySelectorAll("b, p")].length`, "2"},
		{`get("d").contains(get("b")) + "," + get("b").contains(get("d")) + "," + get("b").contains(null) + "," + document.contains(get("b"))`, "true,false,false,true"},
		{`get("d").isConnected + "," + document.createElement("b").isConnected`, "true,false"},
		{`get("d").getRootNode() === document`, "true"},
		{`get("d").localName`, "div"},
		{`get("d").scrollIntoView(), get("d").nodeType === Node.ELEMENT_NODE`, "true"},
	}
	for _, tt := range tests {
		vm := newBoxedVM(t, body)
		got, err := vm.Eval(`function get(id) { return document.getElementById(id); } String(` + "(" + tt.script + "))")
		if err != nil || got != tt.want {
			t.Errorf("%s = %v (%v), want %s", tt.script, got, err, tt.want)
		}
	}
}

func TestIntersectionObserver(t *testing.T) {
	vm := newBoxedVM(t, `<a id="a"></a><b id="b" hidden></b>`)
	if _, err := vm.Eval(`var seen = [];
		var o = new IntersectionObserver(function(entries) {
			entries.forEach(function(e) { seen.push(e.target.id + e.intersectionRatio); });
		});
		o.observe(document.getElementById("a")); o.observe(document.getElementById("b"));`); err != nil {
		t.Fatal(err)
	}
	if got, _ := vm.Eval(`seen.join()`); got != "a1,b0" {
		t.Errorf("seen = %v", got)
	}
}

// Pages that are not driven by coordinates must not see made-up positions.
func TestBoxesAreOptIn(t *testing.T) {
	vm, _, _ := newTestPage(t, `<a id="a"></a>`)
	if got, err := vm.Eval(`typeof document.getElementById("a").getBoundingClientRect + "," + typeof IntersectionObserver`); err != nil || got != "undefined,undefined" {
		t.Errorf("got %v (%v)", got, err)
	}
}
