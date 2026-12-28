package js

import (
	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
)

type eventListener struct {
	callback goja.Callable
	cbValue  goja.Value
	capture  bool
}

type eventStore struct {
	listeners map[dom.Node]map[string][]eventListener
}

func newEventStore() *eventStore {
	return &eventStore{listeners: make(map[dom.Node]map[string][]eventListener)}
}

func (es *eventStore) add(node dom.Node, eventType string, cb goja.Callable, cbVal goja.Value, capture bool) {
	if es.listeners[node] == nil {
		es.listeners[node] = make(map[string][]eventListener)
	}
	es.listeners[node][eventType] = append(es.listeners[node][eventType], eventListener{
		callback: cb,
		cbValue:  cbVal,
		capture:  capture,
	})
}

func (es *eventStore) remove(node dom.Node, eventType string, cbVal goja.Value, capture bool) {
	listeners := es.listeners[node][eventType]
	for i, l := range listeners {
		if l.cbValue.SameAs(cbVal) && l.capture == capture {
			es.listeners[node][eventType] = append(listeners[:i], listeners[i+1:]...)
			return
		}
	}
}

func (es *eventStore) get(node dom.Node, eventType string) []eventListener {
	return es.listeners[node][eventType]
}

// addEventTargetMethods adds addEventListener, removeEventListener, and
// dispatchEvent to a JS object that wraps a dom.Node.
func (b *docBinder) addEventTargetMethods(obj *goja.Object, node dom.Node) {
	_ = obj.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		eventType := call.Argument(0).String()
		cb, ok := goja.AssertFunction(call.Argument(1))
		if !ok {
			return goja.Undefined()
		}
		capture := false
		if len(call.Arguments) > 2 {
			arg2 := call.Argument(2)
			if arg2.ExportType() != nil {
				capture = arg2.ToBoolean()
			}
		}
		b.events.add(node, eventType, cb, call.Argument(1), capture)
		return goja.Undefined()
	})

	_ = obj.Set("removeEventListener", func(call goja.FunctionCall) goja.Value {
		eventType := call.Argument(0).String()
		if _, ok := goja.AssertFunction(call.Argument(1)); !ok {
			return goja.Undefined()
		}
		capture := false
		if len(call.Arguments) > 2 {
			capture = call.Argument(2).ToBoolean()
		}
		b.events.remove(node, eventType, call.Argument(1), capture)
		return goja.Undefined()
	})

	_ = obj.Set("dispatchEvent", func(call goja.FunctionCall) goja.Value {
		evObj := call.Argument(0).ToObject(b.vm.runtime)
		b.dispatchEvent(node, evObj)
		return b.vm.runtime.ToValue(!evObj.Get("defaultPrevented").ToBoolean())
	})
}

// dispatchEvent delivers evObj to target and its ancestors. It returns false
// when a listener called preventDefault.
func (b *docBinder) dispatchEvent(target dom.Node, evObj *goja.Object) bool {
	eventType := evObj.Get("type").String()
	bubbles := evObj.Get("bubbles").ToBoolean()
	_ = evObj.Set("target", b.wrapNode(target))

	stopped := false
	_ = evObj.Set("stopPropagation", func(call goja.FunctionCall) goja.Value {
		stopped = true
		return goja.Undefined()
	})

	path := b.eventPath(target, eventType)

	// Capture phase (root → target, excluding target)
	for i := len(path) - 1; i > 0 && !stopped; i-- {
		b.invokeListeners(path[i], eventType, evObj, func(l eventListener) bool {
			return l.capture && !stopped
		})
	}

	// Target phase
	if !stopped {
		b.invokeListeners(target, eventType, evObj, func(eventListener) bool { return !stopped })
		b.invokeHandler(target, eventType, evObj)
	}

	// Bubble phase (target parent → root)
	if bubbles {
		for i := 1; i < len(path) && !stopped; i++ {
			b.invokeListeners(path[i], eventType, evObj, func(l eventListener) bool {
				return !l.capture && !stopped
			})
			b.invokeHandler(path[i], eventType, evObj)
		}
	}
	return !evObj.Get("defaultPrevented").ToBoolean()
}

// eventPath lists the nodes an event visits, from target up to the window.
func (b *docBinder) eventPath(target dom.Node, eventType string) []dom.Node {
	var path []dom.Node
	for n := target; n != nil; n = n.ParentNode() {
		path = append(path, n)
	}
	// "load" is the one event that does not travel from document to window.
	if path[len(path)-1] == dom.Node(b.doc) && eventType != "load" {
		path = append(path, b.window)
	}
	return path
}

func (b *docBinder) invokeListeners(node dom.Node, eventType string, evObj *goja.Object, want func(eventListener) bool) {
	this := b.wrapNode(node)
	_ = evObj.Set("currentTarget", this)
	// Iterate over a copy: a listener may add or remove listeners.
	for _, l := range append([]eventListener(nil), b.events.get(node, eventType)...) {
		if want(l) {
			b.vm.call(l.callback, this, evObj)
		}
	}
}

// invokeHandler runs the handler set through an "on..." property or attribute.
// Returning false from such a handler cancels the event.
func (b *docBinder) invokeHandler(node dom.Node, eventType string, evObj *goja.Object) {
	handler := b.eventHandler(node, "on"+eventType)
	if handler == nil {
		return
	}
	result := b.vm.call(handler, b.wrapNode(node), evObj)
	if result != nil && result.StrictEquals(b.vm.runtime.ToValue(false)) && evObj.Get("cancelable").ToBoolean() {
		_ = evObj.Set("defaultPrevented", true)
	}
}

func (b *docBinder) eventHandler(node dom.Node, name string) goja.Callable {
	target := b.wrapNode(node)
	if goja.IsNull(target) {
		return nil
	}
	if v := target.ToObject(b.vm.runtime).Get(name); v != nil && !goja.IsUndefined(v) {
		handler, _ := goja.AssertFunction(v)
		return handler
	}

	if b.vm.noEventAttrs {
		return nil
	}
	el, _ := node.(*dom.Element)
	if node == dom.Node(b.window) {
		el = b.doc.Body() // <body onload="..."> belongs to the window
	}
	if el == nil || !el.HasAttribute(name) || b.vm.stopped() {
		return nil
	}
	v, err := b.vm.runtime.RunString("(function(event) {\n" + el.GetAttribute(name) + "\n})")
	if err != nil {
		b.vm.ReportError(err)
		return nil
	}
	handler, _ := goja.AssertFunction(v)
	return handler
}

// setupEventConstructor registers the Event constructor on the VM global.
func (b *docBinder) setupEventConstructor() {
	_ = b.vm.runtime.Set("Event", func(call goja.ConstructorCall) *goja.Object {
		bubbles, cancelable := false, false
		if len(call.Arguments) > 1 && !goja.IsUndefined(call.Argument(1)) {
			opts := call.Argument(1).ToObject(b.vm.runtime)
			if v := opts.Get("bubbles"); v != nil {
				bubbles = v.ToBoolean()
			}
			if v := opts.Get("cancelable"); v != nil {
				cancelable = v.ToBoolean()
			}
		}
		b.initEvent(call.This, call.Argument(0).String(), bubbles, cancelable)
		return call.This
	})
}

// newEvent creates an event object without going through page-visible globals.
func (b *docBinder) newEvent(eventType string, bubbles, cancelable bool) *goja.Object {
	obj := b.vm.runtime.NewObject()
	b.initEvent(obj, eventType, bubbles, cancelable)
	return obj
}

func (b *docBinder) initEvent(obj *goja.Object, eventType string, bubbles, cancelable bool) {
	_ = obj.Set("type", eventType)
	_ = obj.Set("bubbles", bubbles)
	_ = obj.Set("cancelable", cancelable)
	_ = obj.Set("defaultPrevented", false)
	_ = obj.Set("target", goja.Null())
	_ = obj.Set("currentTarget", goja.Null())
	_ = obj.Set("preventDefault", func(goja.FunctionCall) goja.Value {
		if obj.Get("cancelable").ToBoolean() {
			_ = obj.Set("defaultPrevented", true)
		}
		return goja.Undefined()
	})
	_ = obj.Set("stopPropagation", func(goja.FunctionCall) goja.Value {
		return goja.Undefined()
	})
}
