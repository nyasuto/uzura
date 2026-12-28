package js

import (
	"context"
	"errors"

	"github.com/dop251/goja"
)

const (
	maxJSONDepth = 500
	// maxJSONValues limits how much one object can become. A small object that
	// refers to the same parts again and again can expand without bound.
	maxJSONValues = 1_000_000
)

var errTooLarge = errors.New("object is nested too deeply or too large")

// ToJSON returns what JSON.stringify makes of v: "" if that is undefined, and
// an error for a cycle. It is the only safe way to turn an object into data.
// Going through Object.Export, or fmt, follows cycles until the stack of Go
// overflows, which ends the process: that cannot be recovered from.
//
// It can run code of the page, such as getters, so call it within a guard.
func (vm *VM) ToJSON(v goja.Value) (text string, err error) {
	depths, count := make(map[*goja.Object]int), 0
	limit := vm.runtime.ToValue(func(call goja.FunctionCall) goja.Value {
		value := call.Argument(1)
		count++
		depth := 1
		if holder, ok := call.This.(*goja.Object); ok {
			depth += depths[holder]
		}
		if depth > maxJSONDepth || count > maxJSONValues || vm.stopped() {
			panic(vm.runtime.NewGoError(errTooLarge))
		}
		if obj, ok := value.(*goja.Object); ok {
			depths[obj] = depth
		}
		return value
	})
	result, err := vm.stringify(goja.Undefined(), v, limit)
	if err != nil || goja.IsUndefined(result) {
		return "", err
	}
	return result.String(), nil
}

// Describe returns v as text for people: strings as they are, errors with
// their message, other objects as JSON. Call it within a guard, see ToJSON.
func (vm *VM) Describe(v goja.Value) string {
	obj, ok := v.(*goja.Object)
	if symbol, isSymbol := v.(*goja.Symbol); isSymbol {
		return "Symbol(" + symbol.String() + ")"
	} else if !ok {
		return v.String()
	}
	if obj.ClassName() == "Error" {
		return obj.String()
	}
	if text, err := vm.ToJSON(v); err == nil && text != "" {
		return text
	}
	return "[object " + obj.ClassName() + "]"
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
