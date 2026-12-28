package js

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dop251/goja"
)

// maxCallStackSize bounds JavaScript recursion so that a runaway page script
// gets an error instead of exhausting memory.
const maxCallStackSize = 2000

// ErrDocumentGone is returned for scripts whose document was replaced or closed
// before they finished.
var ErrDocumentGone = errors.New("the page navigated or was closed")

// End stops the script that is running, if any, and lets no further one start.
// The owner of the VM calls it when the document is gone, from any goroutine.
func (vm *VM) End() { vm.end() }

// Ended reports whether End was called.
func (vm *VM) Ended() bool { return vm.life.Err() != nil }

// guard runs fn with ctx as its limit. Once ctx is done the running script is
// interrupted and no further page code is started. A Go panic raised by a
// native binding is returned as an error. Guards may be nested.
func (vm *VM) guard(ctx context.Context, fn func() error) (err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if vm.Ended() {
		return ErrDocumentGone
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(vm.life, cancel)()

	outer := vm.ctx
	vm.ctx = ctx
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		vm.runtime.Interrupt(ctx.Err())
		close(interrupted)
	})
	defer func() {
		if r := recover(); r != nil {
			err = panicError(r)
		}
		if !stop() {
			// Wait for the late interrupt, then drop it, so that it cannot
			// hit whatever runs next on this VM.
			<-interrupted
			vm.runtime.ClearInterrupt()
		}
		if vm.Ended() {
			err = ErrDocumentGone
		}
		vm.ctx = outer
	}()
	return vm.withoutValues(fn())
}

func panicError(r interface{}) error {
	if interrupted, ok := r.(*goja.InterruptedError); ok {
		return interrupted
	}
	return fmt.Errorf("javascript binding failed: %v", r)
}

// Guard runs fn, which executes a script of the caller, with ctx as its limit.
// A panic that fn or the runtime raises is returned as an error.
func (vm *VM) Guard(ctx context.Context, fn func() error) error {
	defer vm.beginUserAction()()
	return vm.guard(ctx, fn)
}

// GuardPage is Guard for looking at values, not for running a script of the
// caller.
func (vm *VM) GuardPage(ctx context.Context, fn func() error) error {
	return vm.guard(ctx, fn)
}

// Lock gives the caller exclusive use of the VM until Unlock. It fails with
// ErrDocumentGone, also while it waits, once the document is gone: a script can
// keep a VM busy in ways that nothing interrupts.
func (vm *VM) Lock() error {
	select {
	case vm.busy <- struct{}{}:
		if vm.Ended() {
			vm.Unlock()
			return ErrDocumentGone
		}
		return nil
	case <-vm.life.Done():
		return ErrDocumentGone
	}
}

// Unlock ends the exclusive use of the VM.
func (vm *VM) Unlock() { <-vm.busy }

// stopped reports whether the active guard has run out of time.
func (vm *VM) stopped() bool {
	return vm.ctx != nil && vm.ctx.Err() != nil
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
	fmt.Fprintf(vm.writer, "ERROR: Uncaught %v\n", vm.withoutValues(err))
}

// RunTimers runs the timers that come due within the settle period, and stops
// early when none is left, a navigation is pending or ctx is done.
// Timers that are due later stay queued.
func (vm *VM) RunTimers(ctx context.Context, settle time.Duration) error {
	deadline := time.Now().Add(settle)
	err := vm.guard(ctx, func() error {
		for vm.pendingNav == nil && !vm.stopped() {
			entry := vm.loop.next(deadline)
			if entry == nil {
				return nil
			}
			select {
			case <-vm.ctx.Done():
				return ctx.Err()
			case <-time.After(time.Until(entry.fireAt)):
			}
			vm.loop.take(entry)
			vm.loop.runAs(entry.action, func() { vm.call(entry.callback, goja.Undefined()) })
			vm.loop.rearm(entry)
		}
		return ctx.Err()
	})
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ctx.Err()
	}
	return err
}
