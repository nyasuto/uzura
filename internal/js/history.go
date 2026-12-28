package js

import (
	"net/url"

	"github.com/dop251/goja"
)

// historyEntry is a state of the current document. Documents visited before it
// are not part of the history.
type historyEntry struct {
	state goja.Value
	url   *url.URL
}

type history struct {
	entries []historyEntry
	current int
}

// push adds an entry after the current one and drops those that followed.
func (h *history) push(e historyEntry) {
	h.entries = append(h.entries[:h.current+1], e)
	h.current++
}

// setupHistory defines window.history.
func (b *docBinder) setupHistory() {
	rt := b.vm.runtime
	b.history = history{entries: []historyEntry{{state: goja.Null()}}}
	h := &b.history
	obj := rt.NewObject()

	getter := func(name string, get func() goja.Value) {
		_ = obj.DefineAccessorProperty(name, rt.ToValue(func(goja.FunctionCall) goja.Value { return get() }),
			nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	}
	getter("length", func() goja.Value { return rt.ToValue(len(h.entries)) })
	getter("state", func() goja.Value { return h.entries[h.current].state })
	_ = obj.Set("scrollRestoration", "auto")

	update := func(replace bool) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			target := b.vm.currentURL()
			if arg := call.Argument(2); !goja.IsUndefined(arg) && !goja.IsNull(arg) {
				u, err := b.vm.ResolveURL(arg.String())
				if err != nil || Origin(u) != Origin(target) {
					ex := rt.NewTypeError("history: a page can only use URLs of its own origin, not %q", arg.String())
					_ = ex.Set("name", "SecurityError")
					panic(ex)
				}
				target = u
			}
			h.entries[h.current].url = b.vm.currentURL()
			if replace {
				h.entries[h.current].state = call.Argument(0)
			} else {
				h.push(historyEntry{state: call.Argument(0)})
			}
			b.vm.pageURL = target
			return goja.Undefined()
		}
	}
	_ = obj.Set("pushState", update(false))
	_ = obj.Set("replaceState", update(true))
	_ = obj.Set("back", func(goja.FunctionCall) goja.Value { b.travel(-1); return goja.Undefined() })
	_ = obj.Set("forward", func(goja.FunctionCall) goja.Value { b.travel(1); return goja.Undefined() })
	_ = obj.Set("go", func(call goja.FunctionCall) goja.Value {
		if delta := call.Argument(0).ToInteger(); delta != 0 {
			b.travel(int(delta))
		} else {
			b.reload()
		}
		return goja.Undefined()
	})
	_ = rt.Set("history", obj)
}

// travel moves through the entries of this document, asynchronously as in a
// browser. Leaving the document that way is not supported and does nothing.
func (b *docBinder) travel(delta int) {
	b.vm.loop.post(func() {
		h := &b.history
		to := h.current + delta
		if to < 0 || to >= len(h.entries) || to == h.current {
			return
		}
		from := b.vm.currentURL()
		h.entries[h.current].url = from
		h.current = to
		target := h.entries[to].url
		b.vm.pageURL = target

		ev := b.newEvent("popstate", false, false)
		_ = ev.Set("state", h.entries[to].state)
		b.dispatchEvent(b.window, ev)
		b.fireHashChange(from, target)
	})
}

// moveToFragment handles a navigation within the current document.
func (b *docBinder) moveToFragment(target *url.URL) {
	from := b.vm.currentURL()
	if from.String() == target.String() {
		return
	}
	b.history.entries[b.history.current].url = from
	b.history.push(historyEntry{state: goja.Null()})
	b.vm.pageURL = target
	b.vm.loop.post(func() { b.fireHashChange(from, target) })
}

func (b *docBinder) fireHashChange(from, to *url.URL) {
	if from.EscapedFragment() == to.EscapedFragment() {
		return
	}
	ev := b.newEvent("hashchange", false, false)
	_ = ev.Set("oldURL", from.String())
	_ = ev.Set("newURL", to.String())
	b.dispatchEvent(b.window, ev)
}
