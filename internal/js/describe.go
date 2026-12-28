package js

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/dop251/goja"
)

const (
	maxJSONDepth  = 500
	jsonValueSize = 64 // what a value counts on top of its text
)

// maxJSONSize limits what one value can become, very roughly in bytes. A small
// object that refers to the same parts again and again can expand without
// bound. It is a variable for the tests.
var maxJSONSize = 32 << 20

var errTooLarge = errors.New("nested too deeply or too large")

// ScriptError is an exception that a script threw at its caller. Unlike the
// exception itself it holds only text, so it can be used outside of the VM.
type ScriptError struct{ Message string }

// Error implements the error interface.
func (e *ScriptError) Error() string { return e.Message }

// withoutValues replaces an exception by a ScriptError. Even formatting an
// exception can run code of the page, so none may leave the guard.
func (vm *VM) withoutValues(err error) error {
	exception, ok := err.(*goja.Exception) //nolint:errorlint // errors.As would run code of the page
	if !ok {
		return err
	}
	message := "exception that has no text"
	_ = vm.inspect(func() { message = exception.Error() })
	return &ScriptError{message}
}

// inspect runs fn, which looks at a value and with that can run code of the
// page, such as getters. It returns what that code throws. If the code
// navigates, it is not the caller who wants to.
func (vm *VM) inspect(fn func()) *goja.Exception {
	outer := vm.userAction
	vm.userAction = false
	defer func() { vm.userAction = outer }()
	return vm.runtime.Try(fn)
}

// ClassOf returns the class of an object, such as Array.
func (vm *VM) ClassOf(obj *goja.Object) string {
	class := "Object" // a revoked proxy throws
	_ = vm.inspect(func() { class = obj.ClassName() })
	return class
}

// ToJSON returns what JSON.stringify makes of v: "" if that is undefined, and
// an error for a cycle. It is the only safe way to turn an object into data.
// Going through Object.Export, or fmt, follows cycles until the stack of Go
// overflows, which ends the process: that cannot be recovered from.
//
// It can run code of the page, such as getters, so call it within a guard.
func (vm *VM) ToJSON(v goja.Value) (string, error) {
	budget := jsonBudget{depths: make(map[*goja.Object]int)}
	limit := vm.runtime.ToValue(func(call goja.FunctionCall) goja.Value {
		value := call.Argument(1)
		if !budget.allows(call.This, call.Argument(0), value) || vm.stopped() {
			panic(vm.runtime.ToValue(errTooLarge.Error()))
		}
		return value
	})
	var result goja.Value
	var err error
	thrown := vm.inspect(func() {
		if !budget.allows(nil, goja.Undefined(), v) { // before the engine lists the keys of v
			err = errTooLarge
			return
		}
		result, err = vm.stringify(goja.Undefined(), v, limit)
	})
	if thrown != nil {
		err = thrown
	}
	if exception, ok := err.(*goja.Exception); ok { //nolint:errorlint // see withoutValues
		message := "exception that has no text"
		_ = vm.inspect(func() { message = exception.Value().String() })
		return "", &ScriptError{message}
	}
	if err != nil || goja.IsUndefined(result) {
		return "", err
	}
	return result.String(), nil
}

// jsonBudget keeps track of how much of a value has been written as JSON.
type jsonBudget struct {
	depths map[*goja.Object]int
	size   int
}

// allows adds the property key of holder and reports whether value may still
// be written.
func (b *jsonBudget) allows(holder, key, value goja.Value) bool {
	depth := 1
	if parent, ok := holder.(*goja.Object); ok {
		depth += b.depths[parent]
	}
	b.size += jsonValueSize + len(key.String())
	switch v := value.(type) {
	case goja.String:
		b.size += v.Length()
	case *goja.Object:
		b.depths[v] = depth
		if v.ClassName() == "String" { // new String("...")
			b.size += len(v.String())
		}
		// The engine lists all keys of a typed array before it writes one.
		if t := v.ExportType(); t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Interface {
			b.size += jsonValueSize * reflect.ValueOf(v.Export()).Len()
		}
	}
	return depth <= maxJSONDepth && b.size <= maxJSONSize
}

// Describe returns v as text for people: strings as they are, errors with
// their message, other objects as JSON, or why there is none. Call it within a
// guard, see ToJSON.
func (vm *VM) Describe(v goja.Value) (text string) {
	obj, ok := v.(*goja.Object)
	if symbol, isSymbol := v.(*goja.Symbol); isSymbol {
		return "Symbol(" + symbol.String() + ")"
	} else if !ok {
		return v.String()
	}
	class := vm.ClassOf(obj)
	if class == "Error" && vm.inspect(func() { text = obj.String() }) == nil {
		return text
	}
	text, err := vm.ToJSON(v)
	switch {
	case err != nil:
		return fmt.Sprintf("[object %s] (%v)", class, err)
	case text == "":
		return "[object " + class + "]"
	}
	return text
}

// EvalText runs a script of the caller and describes its value. The script is
// interrupted when ctx is done.
func (vm *VM) EvalText(ctx context.Context, src string) (text string, err error) {
	var value goja.Value
	err = vm.Guard(ctx, func() (evalErr error) {
		value, evalErr = vm.EvalRaw(src)
		return evalErr
	})
	if err != nil {
		return "", err
	}
	err = vm.GuardPage(ctx, func() error {
		text = vm.Describe(value)
		return ctx.Err() // which can be why there is no better text
	})
	return text, err
}
