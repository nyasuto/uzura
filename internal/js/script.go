package js

import (
	"context"
	"fmt"
	"strings"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
)

// ScriptLoader returns the source of the external script at url, which is
// absolute.
type ScriptLoader func(ctx context.Context, url string) (string, error)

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

// HasPageCode reports whether loading doc runs any of its JavaScript: a script
// or a load handler on the body.
func HasPageCode(doc *dom.Document) bool {
	if body := doc.Body(); body != nil && body.HasAttribute("onload") {
		return true
	}
	return len(runnableScripts(doc)) > 0
}

// ExternalScripts returns the absolute URLs of the scripts that loading the
// bound document fetches, in the order in which they run. Scripts with an
// unusable URL are left out; LoadScripts reports them.
func (vm *VM) ExternalScripts() []string {
	if vm.binder == nil {
		return nil
	}
	var urls []string
	for _, s := range runnableScripts(vm.binder.doc) {
		if !s.HasAttribute("src") {
			continue
		}
		if u, err := vm.ResolveURL(s.GetAttribute("src")); err == nil {
			urls = append(urls, u.String())
		}
	}
	return urls
}

// runnableScripts returns the scripts of doc in the order in which they run.
func runnableScripts(doc *dom.Document) []*dom.Element {
	var now, deferred []*dom.Element
	for _, s := range doc.GetElementsByTagName("script") {
		if !isClassicScript(s) {
			continue
		}
		external := s.HasAttribute("src")
		if s.HasAttribute("defer") || (external && s.HasAttribute("async")) {
			deferred = append(deferred, s)
		} else {
			now = append(now, s)
		}
	}
	return append(now, deferred...)
}

func executeScripts(vm *VM, doc *dom.Document, load ScriptLoader) []error {
	var errs []error
	for _, s := range runnableScripts(doc) {
		if load == nil && s.HasAttribute("src") {
			continue
		}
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
		u, err := vm.ResolveURL(name)
		if err != nil {
			return err
		}
		if code, err = load(vm.ctx, u.String()); err != nil {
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
