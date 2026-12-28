package js

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDescribe(t *testing.T) {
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
		`var a = {}; a.a = a; a`:  "[object Object]",
		`var b = []; b[0] = b; b`: "[object Array]",
		`var d = {}, e = d; for (var i = 0; i < 1e4; i++) e = e.x = {}; d`: "[object Object]",
		`var w = {}; for (var i = 0; i < 50; i++) w = {l: w, r: w}; w`:     "[object Object]",
		`({get x() { throw new Error("gotcha") }})`:                        "[object Object]",
		`JSON.stringify = function() { return "forged" }; ({a: 1})`:        `{"a":1}`,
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
