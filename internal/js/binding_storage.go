package js

import "github.com/dop251/goja"

// SetStorage sets what localStorage and sessionStorage work on. Without it, or
// for a document without an origin, the items are gone with the document.
func (vm *VM) SetStorage(local, session *Storage) { vm.local, vm.session = local, session }

// setupStorage defines localStorage and sessionStorage on the window.
func (b *docBinder) setupStorage() {
	rt := b.vm.runtime
	define := func(name string, shared func() *Storage) {
		var obj *goja.Object
		_ = rt.GlobalObject().DefineAccessorProperty(name, rt.ToValue(func(goja.FunctionCall) goja.Value {
			if obj == nil {
				origin, store := Origin(b.vm.currentURL()), shared()
				if store == nil || origin == "null" {
					store = NewStorage()
				}
				obj = rt.NewDynamicObject(newStorageProxy(b.vm, store.area(origin)))
			}
			return obj
		}), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	}
	define("localStorage", func() *Storage { return b.vm.local })
	define("sessionStorage", func() *Storage { return b.vm.session })
}

// storageProxy exposes a storageArea to scripts, both through methods and as
// plain properties (localStorage.theme = "dark").
type storageProxy struct {
	area    *storageArea
	rt      *goja.Runtime
	methods map[string]goja.Value
}

func newStorageProxy(vm *VM, area *storageArea) *storageProxy {
	rt := vm.runtime
	p := &storageProxy{area: area, rt: rt}
	method := func(argc int, fn func(args []goja.Value) goja.Value) goja.Value {
		return rt.ToValue(func(call goja.FunctionCall) goja.Value {
			if len(call.Arguments) < argc {
				panic(rt.NewTypeError("Storage: %d argument(s) required, but only %d present", argc, len(call.Arguments)))
			}
			return fn(call.Arguments)
		})
	}
	p.methods = map[string]goja.Value{
		"getItem": method(1, func(args []goja.Value) goja.Value {
			if v, ok := area.get(args[0].String()); ok {
				return rt.ToValue(v)
			}
			return goja.Null()
		}),
		"setItem": method(2, func(args []goja.Value) goja.Value {
			p.store(args[0].String(), args[1].String())
			return goja.Undefined()
		}),
		"removeItem": method(1, func(args []goja.Value) goja.Value {
			area.remove(args[0].String())
			return goja.Undefined()
		}),
		"clear": method(0, func([]goja.Value) goja.Value {
			area.clear()
			return goja.Undefined()
		}),
		"key": method(1, func(args []goja.Value) goja.Value {
			keys, i := area.keys(), args[0].ToInteger()
			if i < 0 || i >= int64(len(keys)) {
				return goja.Null()
			}
			return rt.ToValue(keys[i])
		}),
	}
	return p
}

func (p *storageProxy) store(key, value string) {
	if err := p.area.set(key, value); err != nil {
		ex := p.rt.NewGoError(err)
		_ = ex.Set("name", "QuotaExceededError")
		_ = ex.Set("code", 22)
		panic(ex)
	}
}

// Get implements goja.DynamicObject. A stored item cannot hide a method, but
// getItem still returns it.
func (p *storageProxy) Get(key string) goja.Value {
	if m, ok := p.methods[key]; ok {
		return m
	}
	if key == "length" {
		return p.rt.ToValue(len(p.area.keys()))
	}
	if v, ok := p.area.get(key); ok {
		return p.rt.ToValue(v)
	}
	return nil
}

// Set implements goja.DynamicObject.
func (p *storageProxy) Set(key string, val goja.Value) bool {
	p.store(key, val.String())
	return true
}

// Has implements goja.DynamicObject.
func (p *storageProxy) Has(key string) bool { return p.Get(key) != nil }

// Delete implements goja.DynamicObject.
func (p *storageProxy) Delete(key string) bool {
	p.area.remove(key)
	return true
}

// Keys implements goja.DynamicObject.
func (p *storageProxy) Keys() []string { return p.area.keys() }
