package js

import (
	"context"
	"fmt"

	"github.com/dop251/goja"
)

// maxCallStackSize bounds JavaScript recursion so that a runaway page script
// gets an error instead of exhausting memory.
const maxCallStackSize = 2000

// guard runs fn with ctx as its limit. Once ctx is done the running script is
// interrupted and no further page code is started. A Go panic raised by a
// native binding is returned as an error. Guards may be nested.
func (vm *VM) guard(ctx context.Context, fn func() error) (err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}

	outer := vm.ctx
	vm.ctx = ctx
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		vm.runtime.Interrupt(ctx.Err())
		close(interrupted)
	})
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("javascript binding failed: %v", r)
		}
		if !stop() {
			// Wait for the late interrupt, then drop it, so that it cannot
			// hit whatever runs next on this VM.
			<-interrupted
			vm.runtime.ClearInterrupt()
		}
		vm.ctx = outer
	}()
	return fn()
}

// stopped reports whether the active guard has run out of time.
func (vm *VM) stopped() bool {
	return vm.ctx != nil && vm.ctx.Err() != nil
}

// scriptContext is the limit for what page code does right now.
func (vm *VM) scriptContext() context.Context {
	if vm.ctx != nil {
		return vm.ctx
	}
	return vm.life
}

// EvalContext is Eval with a limit: the script is interrupted when ctx is done.
func (vm *VM) EvalContext(ctx context.Context, src string) (result interface{}, err error) {
	err = vm.guard(ctx, func() error {
		var evalErr error
		result, evalErr = vm.Eval(src)
		return evalErr
	})
	return result, err
}

// call invokes a page callback. Errors are reported to the console, as a
// browser does, because a failing callback must not affect its caller.
func (vm *VM) call(cb goja.Callable, this goja.Value, args ...goja.Value) goja.Value {
	if vm.stopped() {
		return goja.Undefined()
	}
	v, err := cb(this, args...)
	if err != nil {
		vm.ReportError(err)
		return goja.Undefined()
	}
	return v
}

// ReportError writes an uncaught script error to the console writer.
func (vm *VM) ReportError(err error) {
	fmt.Fprintf(vm.writer, "ERROR: Uncaught %v\n", err)
}
