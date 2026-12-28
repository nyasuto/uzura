package js

import (
	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
)

// reflectedAttributes maps JS string properties to the attribute behind them.
var reflectedAttributes = map[string]string{
	"id": "id", "className": "class", "name": "name", "type": "type",
}

// booleanAttributes are attributes whose presence is exposed as a boolean.
var booleanAttributes = []string{"checked", "disabled", "required", "selected"}

// addFormProperties adds the reflected attributes and the members that links,
// forms and form controls need.
func (b *docBinder) addFormProperties(obj *goja.Object, el *dom.Element) {
	rt := b.vm.runtime
	accessor := func(name string, get func() interface{}, set func(goja.Value)) {
		setter := goja.Value(nil)
		if set != nil {
			setter = rt.ToValue(func(call goja.FunctionCall) goja.Value {
				set(call.Argument(0))
				return goja.Undefined()
			})
		}
		_ = obj.DefineAccessorProperty(name, rt.ToValue(func(goja.FunctionCall) goja.Value {
			return rt.ToValue(get())
		}), setter, goja.FLAG_FALSE, goja.FLAG_TRUE)
	}

	for prop, attr := range reflectedAttributes {
		accessor(prop,
			func() interface{} { return el.GetAttribute(attr) },
			func(v goja.Value) { el.SetAttribute(attr, v.String()) })
	}
	for _, attr := range booleanAttributes {
		accessor(attr,
			func() interface{} { return el.HasAttribute(attr) },
			func(v goja.Value) { setBoolAttribute(el, attr, v.ToBoolean()) })
	}
	accessor("value",
		func() interface{} { return controlValue(el) },
		func(v goja.Value) { b.setValue(el, v.String(), false) })

	// There is no rendering, so styles are accepted but have no effect.
	_ = obj.Set("style", rt.NewObject())

	_ = obj.Set("click", func(goja.FunctionCall) goja.Value {
		b.click(el)
		return goja.Undefined()
	})

	switch el.LocalName() {
	case "a", "area":
		b.addURLProperty(obj, el, "href")
	case "form":
		b.addURLProperty(obj, el, "action")
		accessor("method",
			func() interface{} { return formMethod(el, nil) },
			func(v goja.Value) { el.SetAttribute("method", v.String()) })
		accessor("elements", func() interface{} { return b.wrapElementList(b.formControls(el)) }, nil)
		_ = obj.Set("submit", func(goja.FunctionCall) goja.Value {
			b.submit(el, nil)
			return goja.Undefined()
		})
		_ = obj.Set("requestSubmit", func(call goja.FunctionCall) goja.Value {
			var submitter *dom.Element
			if arg := call.Argument(0); !goja.IsUndefined(arg) && !goja.IsNull(arg) {
				submitter, _ = b.unwrapNode(arg).(*dom.Element)
			}
			b.requestSubmit(el, submitter)
			return goja.Undefined()
		})
		accessor("noValidate",
			func() interface{} { return el.HasAttribute("novalidate") },
			func(v goja.Value) { setBoolAttribute(el, "novalidate", v.ToBoolean()) })
		b.addFormValidation(obj, el)
	case "input", "button", "select", "textarea":
		b.addValidationProperties(obj, el)
		accessor("form", func() interface{} {
			if form := b.formOwner(el); form != nil {
				return b.wrapElement(form)
			}
			return goja.Null()
		}, nil)
	}
}

// addURLProperty exposes a URL attribute; reading it gives the absolute URL.
func (b *docBinder) addURLProperty(obj *goja.Object, el *dom.Element, attr string) {
	_ = obj.DefineAccessorProperty(attr,
		b.vm.runtime.ToValue(func(goja.FunctionCall) goja.Value {
			raw := el.GetAttribute(attr)
			if !el.HasAttribute(attr) {
				return b.vm.runtime.ToValue("")
			}
			if u, err := b.vm.ResolveURL(raw); err == nil {
				raw = u.String()
			}
			return b.vm.runtime.ToValue(raw)
		}),
		b.vm.runtime.ToValue(func(call goja.FunctionCall) goja.Value {
			el.SetAttribute(attr, call.Argument(0).String())
			return goja.Undefined()
		}),
		goja.FLAG_FALSE, goja.FLAG_TRUE)
}
