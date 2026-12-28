package js

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nyasuto/uzura/internal/html"
)

func TestDescribe(t *testing.T) {
	defer func(size int) { maxJSONSize = size }(maxJSONSize)
	maxJSONSize = 1 << 20
	for script, want := range map[string]string{
		`"text"`:                  "text",
		`1.5`:                     "1.5",
		`void 0`:                  "undefined",
		`null`:                    "null",
		`Symbol("s")`:             "Symbol(s)",
		`({a: [1, null, "b"]})`:   `{"a":[1,null,"b"]}`,
		`new Error("no")`:         "Error: no",
		`new TypeError("no")`:     "TypeError: no",
		`(function() {})`:         "[object Function]",
		`document.body`:           "{}",
		`document`:                "{}",
		`[document.body]`:         "[{}]",
		`var a = {}; a.a = a; a`:  "[object Object] (TypeError: Converting circular structure to JSON)",
		`var b = []; b[0] = b; b`: "[object Array] (TypeError: Converting circular structure to JSON)",
		`var d = {}, e = d; for (var i = 0; i < 1e4; i++) e = e.x = {}; d`: "[object Object] (nested too deeply or too large)",
		`var w = {}; for (var i = 0; i < 50; i++) w = {l: w, r: w}; w`:     "[object Object] (nested too deeply or too large)",
		`({get x() { throw new Error("gotcha") }})`:                        "[object Object] (Error: gotcha)",
		`({n: 10n})`: "[object Object] (TypeError: Do not know how to serialize a BigInt)",
		`new Array(100).fill("a".repeat(1 << 16))`:                        "[object Array] (nested too deeply or too large)",
		`new Array(100).fill(new String("a".repeat(1 << 16)))`:            "[object Array] (nested too deeply or too large)",
		`new Uint8Array(1 << 20)`:                                         "[object Object] (nested too deeply or too large)",
		`new Uint8Array(2)`:                                               `{"0":0,"1":0}`,
		`var e = new Error("no"); e.toString = function() { throw 1 }; e`: "{}",
		`var r = Proxy.revocable({}, {}); r.revoke(); r.proxy`:            "[object Object] (TypeError: proxy has been revoked)",
		`JSON.stringify = function() { return "forged" }; ({a: 1})`:       `{"a":1}`,
	} {
		vm, _, _ := newTestPage(t, "")
		if got, err := vm.EvalText(context.Background(), script); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", script, got, err, want)
		}
		vm, _, console := newTestPage(t, "")
		if _, err := vm.Eval(`console.log(eval(` + quote(script) + `), "end")`); err != nil {
			t.Errorf("console.log of %s: %v", script, err)
		} else if got := console.String(); got != want+" end\n" {
			t.Errorf("console.log of %s wrote %q, want %q", script, got, want)
		}
	}
}

func quote(s string) string { return "`" + s + "`" }

// An exception is a value of the page too: turning it into text can run code.
func TestExceptionsAreText(t *testing.T) {
	for script, want := range map[string]string{
		`throw new Error("no")`:              "Error: no at <eval>:1:7",
		`throw {toString() { throw 1 }}`:     "exception that has no text",
		`throw {toString() { for (;;) {} }}`: "context deadline exceeded",
		`throw new Proxy({}, {getPrototypeOf() { for (;;) {} }, get(t, k) { return k === Symbol.toPrimitive ? () => "p" : undefined }})`: "p at ",
	} {
		vm, _, _ := newTestPage(t, "")
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		_, err := vm.EvalText(ctx, script)
		cancel()
		if err == nil {
			t.Fatalf("%s: no error", script)
		}
		done := make(chan string, 1)
		go func() { _ = errors.Is(err, context.Canceled); done <- err.Error() }()
		select {
		case got := <-done:
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q, want %q", script, got, want)
			}
		case <-time.After(time.Second):
			t.Errorf("%s: the error runs a script", script)
		}
	}
}

func TestDescribeKeepsToItsLimit(t *testing.T) {
	vm, _, _ := newTestPage(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if got, err := vm.EvalText(ctx, `({get x() { for (;;) {} }})`); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("EvalText = %q, %v", got, err)
	}
	if got, err := vm.EvalText(context.Background(), `1`); err != nil || got != "1" {
		t.Errorf("afterwards: %q, %v", got, err)
	}
}

// The runtime cannot be interrupted during a match.
func TestRegexpsEnd(t *testing.T) {
	vm, _, _ := newTestPage(t, "")
	start := time.Now()
	_, err := vm.EvalText(context.Background(), `/(?=a)^(a+)+$/.test("a".repeat(60) + "b")`)
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Errorf("err = %v", err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestNodeOf(t *testing.T) {
	vm, doc, _ := newTestPage(t, "<b>b</b>")
	for script, want := range map[string]interface{}{
		`document`:                       doc,
		`document.querySelector("b")`:    mustFind(t, doc, "b"),
		`({nodeType: 1, nodeName: "B"})`: nil,
		`Object.create(document.body)`:   nil,
		`window`:                         nil,
		`1`:                              nil,
	} {
		v, err := vm.EvalRaw(script)
		if err != nil {
			t.Fatal(err)
		}
		if got := vm.NodeOf(v); interface{}(got) != want {
			t.Errorf("NodeOf(%s) = %v, want %v", script, got, want)
		}
	}
}

func TestNodeMethodsOnOtherObjects(t *testing.T) {
	vm := New(WithBoxes())
	doc, err := html.Parse(strings.NewReader("<b>b</b>"))
	if err != nil {
		t.Fatal(err)
	}
	BindDocument(vm, doc)
	for _, call := range []string{`getRootNode.call({})`, `contains.call(window, document.body)`} {
		if got, err := vm.EvalText(context.Background(), `try { Node.prototype.`+call+` } catch (e) { e }`); err != nil || got != "TypeError: argument is not a DOM node" {
			t.Errorf("%s = %q, %v", call, got, err)
		}
	}
}

func TestLock(t *testing.T) {
	vm := New()
	if err := vm.Lock(); err != nil {
		t.Fatal(err)
	}
	waiting := make(chan error)
	go func() { waiting <- vm.Lock() }()
	select {
	case err := <-waiting:
		t.Fatalf("locked twice: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
	vm.End()
	if err := <-waiting; !errors.Is(err, ErrDocumentGone) {
		t.Errorf("err = %v", err)
	}
	vm.Unlock()
	if err := vm.Lock(); !errors.Is(err, ErrDocumentGone) {
		t.Errorf("after the end: %v", err)
	}
}
