package js

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLoadScriptsOrder(t *testing.T) {
	vm, _, console := newTestPage(t, `
		<script>
			console.log("inline " + document.readyState);
			document.addEventListener("DOMContentLoaded", function() { console.log("ready " + document.readyState); });
			window.addEventListener("load", function() { console.log("load " + document.readyState); });
			window.onload = function() { console.log("onload"); };
		</script>
		<script type="application/json">{"not": "code"}</script>
		<script type="module">console.log("module");</script>
		<script nomodule>console.log("nomodule");</script>
		<template><script>console.log("template");</script></template>
		<script>undefinedFunction();</script>
		<script>console.log("after error");</script>`)
	got := console.String()
	want := []string{"inline loading", "after error", "module", "ERROR: Uncaught ReferenceError", "ready interactive", "load complete", "onload"}
	last := -1
	for _, w := range want {
		i := strings.Index(got, w)
		if i <= last {
			t.Errorf("%q missing or out of order in:\n%s", w, got)
		}
		last = i
	}
	for _, bad := range []string{"template", "nomodule", "SyntaxError"} {
		if strings.Contains(got, bad) {
			t.Errorf("console contains %q:\n%s", bad, got)
		}
	}
	if v, _ := vm.Eval(`document.body === document.body && document.location === window.location`); v != true {
		t.Error("elements and location must keep their identity")
	}
}

// A hostile or broken page must not hang or crash the browser.
func TestRunawayScripts(t *testing.T) {
	tests := map[string]string{
		"endless loop":     `while (true) {}`,
		"loop in listener": `document.addEventListener("DOMContentLoaded", function() { while (true) {} });`,
		"loop in second":   `function f() { while (true) {} } window.addEventListener("load", f); window.addEventListener("load", function() { f(); });`,
		"recursion":        `function f() { f(); } f();`,
		"event recursion":  `document.addEventListener("x", function() { document.dispatchEvent(new Event("x")); }); document.dispatchEvent(new Event("x"));`,
		"node cycle":       `document.body.appendChild(document.documentElement);`,
		"foreign child":    `document.body.removeChild(document.head);`,
	}
	for name, script := range tests {
		t.Run(name, func(t *testing.T) {
			vm, _, _ := newTestPage(t, "")
			body := mustFind(t, vm.binder.doc, "body")
			el := vm.binder.doc.CreateElement("script")
			el.SetTextContent(script)
			body.AppendChild(el)

			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			done := make(chan struct{})
			go func() { _ = vm.LoadScripts(ctx, nil); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("LoadScripts did not stop")
			}
			if v, err := vm.EvalContext(context.Background(), `1 + 1`); err != nil || v != int64(2) {
				t.Errorf("VM unusable afterwards: %v, %v", v, err)
			}
		})
	}
}

func TestRunTimers(t *testing.T) {
	vm, _, _ := newTestPage(t, `<script>
		var log = [];
		setTimeout(function() { log.push("late"); }, 60000);
		setTimeout(function() { log.push("soon"); }, 10);
		var n = 0; setInterval(function() { n++; }, 5);
	</script>`)
	start := time.Now()
	if err := vm.RunTimers(context.Background(), 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
	if v, _ := vm.Eval(`log.join() === "soon" && n > 1`); v != true {
		t.Error("due timers must run and later ones must wait")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := vm.RunTimers(ctx, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}
