package js

import (
	"context"
	"errors"
	"time"

	"github.com/dop251/goja"
)

const (
	// networkWait limits how long RunTimers waits for the requests of a page.
	networkWait = 5 * time.Second
	// networkGrace is how long timers may still start once a response has been
	// handled, since frameworks render from a timer. It is short, so that a page
	// that polls its server does not count as busy.
	networkGrace = 100 * time.Millisecond
)

// ErrPromisePending is returned when a promise cannot settle any more, because
// the page has no timer or request left that could do it.
var ErrPromisePending = errors.New("the promise never settles")

// fire runs a timer that is due.
func (vm *VM) fire(entry *timerEntry) {
	vm.loop.take(entry)
	vm.call(entry.callback, goja.Undefined(), entry.args...)
	vm.loop.rearm(entry)
}

// sleep waits until the loop changes, ctx is done or the time until is
// reached. A zero until means no time limit.
func sleep(ctx context.Context, changed <-chan struct{}, until time.Time) {
	var timeC <-chan time.Time
	if !until.IsZero() {
		timer := time.NewTimer(time.Until(until))
		defer timer.Stop()
		timeC = timer.C
	}
	select {
	case <-ctx.Done():
	case <-changed:
	case <-timeC:
	}
}

// RunTimers lets the page finish what it started: it runs the timers that come
// due within the settle period and waits, for a limited time, for the requests
// the page has sent. It stops early when nothing is left, a navigation is
// pending or ctx is done. Timers that are due later stay queued.
func (vm *VM) RunTimers(ctx context.Context, settle time.Duration) error {
	start := time.Now()
	timersUntil, networkUntil := start.Add(settle), start.Add(networkWait)
	err := vm.guard(ctx, func() error {
		for !vm.halted() {
			changed := vm.loop.watch()
			if task := vm.loop.nextTask(); task != nil {
				task()
				if t := time.Now().Add(networkGrace); t.After(timersUntil) && t.Before(networkUntil) {
					timersUntil = t
				}
				continue
			}
			until, waiting := timersUntil, vm.loop.waiting()
			if waiting && networkUntil.After(until) {
				until = networkUntil
			}
			next := vm.loop.first()
			switch {
			case next != nil && !next.fireAt.After(until):
				if time.Now().Before(next.fireAt) {
					sleep(ctx, changed, next.fireAt)
				} else {
					vm.fire(next)
				}
			case waiting && time.Now().Before(until):
				sleep(ctx, changed, until)
			default:
				return nil
			}
		}
		return ctx.Err()
	})
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ctx.Err()
	}
	return err
}

// RunEventLoop runs tasks and timers until none is left, however long it takes.
func (vm *VM) RunEventLoop() {
	ctx := context.Background()
	_ = vm.guard(ctx, func() error {
		for !vm.halted() {
			changed := vm.loop.watch()
			if task := vm.loop.nextTask(); task != nil {
				task()
				continue
			}
			next := vm.loop.first()
			switch {
			case next != nil && time.Now().Before(next.fireAt):
				sleep(ctx, changed, next.fireAt)
			case next != nil:
				vm.fire(next)
			case vm.loop.waiting():
				sleep(ctx, changed, time.Time{})
			default:
				return nil
			}
		}
		return nil
	})
}

// Step runs the tasks and timers that are due now, each at most once, and
// wakes those who Wait: page code has run and may have changed something.
func (vm *VM) Step(ctx context.Context) error {
	now := time.Now()
	defer vm.loop.notify()
	return vm.guard(ctx, func() error {
		for !vm.halted() {
			if task := vm.loop.nextTask(); task != nil {
				task()
				continue
			}
			next := vm.loop.first()
			if next == nil || next.fireAt.After(now) {
				return nil
			}
			vm.fire(next)
		}
		return ctx.Err()
	})
}

// Wait blocks until there may be something to do for Step. It does not run
// page code, so another goroutine may use the VM meanwhile. changed comes from
// Watch, called before the last look at the page.
func (vm *VM) Wait(ctx context.Context, changed <-chan struct{}) {
	var until time.Time
	if next := vm.loop.first(); next != nil {
		until = next.fireAt
	}
	sleep(ctx, changed, until)
}

// Watch returns a channel that is closed when the page has something new to
// do, or page code has run.
func (vm *VM) Watch() <-chan struct{} { return vm.loop.watch() }

// Idle reports whether the page has no timer, task or request left.
func (vm *VM) Idle() bool { return vm.loop.idle() }
