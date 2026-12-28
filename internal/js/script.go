package js

import (
	"context"
	"fmt"
	"strings"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
)

// ScriptLoader returns the source of an external script. src is the value of
// the src attribute.
type ScriptLoader func(src string) (string, error)

// ExecuteScripts finds and executes all inline <script> tags in document order.
// Deferred scripts run after all non-deferred scripts.
// Errors in individual scripts do not stop execution of subsequent scripts.
// Returns a slice of errors from scripts that threw.
func ExecuteScripts(vm *VM, doc *dom.Document) []error {
	return executeScripts(vm, doc, nil)
}

// LoadScripts runs the scripts of the bound document as a page load does:
// inline and external scripts, then DOMContentLoaded and load. It stops when
// ctx is done or the page navigates away. Script errors are reported to the
// console and do not fail the load; only ctx ending or a broken binding does.
func (vm *VM) LoadScripts(ctx context.Context, load ScriptLoader) error {
	return vm.act(ctx, func(b *docBinder) error {
		b.readyState = "loading"
		defer func() { b.readyState = "complete" }()

		for _, err := range executeScripts(vm, b.doc, load) {
			vm.ReportError(err)
		}
		if vm.halted() {
			return ctx.Err()
		}
		b.readyState = "interactive"
		b.dispatchEvent(b.doc, b.newEvent("DOMContentLoaded", true, false))
		if vm.halted() {
			return ctx.Err()
		}
		b.readyState = "complete"
		b.dispatchEvent(b.window, b.newEvent("load", false, false))
		return ctx.Err()
	})
}

// halted reports whether the page must not run any more scripts.
func (vm *VM) halted() bool { return vm.stopped() || vm.pendingNav != nil }

func executeScripts(vm *VM, doc *dom.Document, load ScriptLoader) []error {
	var now, deferred []*dom.Element
	for _, s := range doc.GetElementsByTagName("script") {
		external := s.HasAttribute("src")
		if (external && load == nil) || !isClassicScript(s) {
			continue
		}
		if s.HasAttribute("defer") || (external && s.HasAttribute("async")) {
			deferred = append(deferred, s)
		} else {
			now = append(now, s)
		}
	}

	var errs []error
	for _, s := range append(now, deferred...) {
		if vm.halted() {
			break
		}
		if err := execScript(vm, s, load); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// isClassicScript reports whether a <script> holds JavaScript that can run
// here, rather than a module or a data block such as JSON.
func isClassicScript(s *dom.Element) bool {
	if closestElement(s, "template") != nil {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(s.GetAttribute("type")))
	switch t {
	case "", "text/javascript", "application/javascript", "text/ecmascript",
		"application/ecmascript", "application/x-javascript", "text/x-javascript":
		return true
	}
	return false
}

func execScript(vm *VM, s *dom.Element, load ScriptLoader) error {
	name, code := "inline script", s.TextContent()
	if s.HasAttribute("src") {
		name = s.GetAttribute("src")
		var err error
		if code, err = load(name); err != nil {
			return err
		}
	}
	if code == "" {
		return nil
	}
	prog, err := goja.Compile(name, code, false)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	_, err = vm.runtime.RunProgram(prog)
	return err
}
