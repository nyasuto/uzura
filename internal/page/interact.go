package page

import (
	"context"
	"time"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
)

// Click clicks el and, if that follows a link, submits a form or makes a
// script navigate, loads the new page. It reports whether that happened.
// After a navigation the elements of the old document are no longer usable.
func (p *Page) Click(ctx context.Context, el *dom.Element) (navigated bool, err error) {
	return p.Run(ctx, SettleTime, func(vm *js.VM) error { return vm.Click(ctx, el) })
}

// Fill sets the value of a form control as a user would.
func (p *Page) Fill(ctx context.Context, el *dom.Element, value string) (navigated bool, err error) {
	return p.Run(ctx, SettleTime, func(vm *js.VM) error { return vm.Fill(ctx, el, value) })
}

// Submit submits the form that el is or belongs to.
func (p *Page) Submit(ctx context.Context, el *dom.Element) (navigated bool, err error) {
	return p.Run(ctx, SettleTime, func(vm *js.VM) error { return vm.Submit(ctx, el) })
}

// Evaluate runs a script in the page and then handles its consequences, such
// as setting location.href. The value is that of the script itself.
func (p *Page) Evaluate(ctx context.Context, script string) (value interface{}, navigated bool, err error) {
	navigated, err = p.Run(ctx, SettleTime, func(vm *js.VM) error {
		var evalErr error
		value, evalErr = vm.EvalContext(ctx, script)
		return evalErr
	})
	return value, navigated, err
}

// Run gives action exclusive use of the VM, lets timers that come due within
// settle run, and then performs the navigation that was asked for, if any. It
// reports whether that happened. action must not call Run.
func (p *Page) Run(ctx context.Context, settle time.Duration, action func(*js.VM) error) (navigated bool, err error) {
	nav, err := p.runInVM(ctx, settle, action)
	if err != nil || nav == nil {
		return false, err
	}
	// The VM is free while the new page loads: an interceptor may need it.
	return p.navigate(ctx, nav, p.URL())
}

func (p *Page) runInVM(ctx context.Context, settle time.Duration, action func(*js.VM) error) (nav *js.Navigation, err error) {
	err = p.WithVM(func(vm *js.VM) error {
		if actionErr := action(vm); actionErr != nil {
			vm.TakeNavigation() // a failed action must not navigate later
			return actionErr
		}
		if timerErr := vm.RunTimers(ctx, settle); timerErr != nil {
			return timerErr
		}
		nav = vm.TakeNavigation()
		if nav != nil && !p.enableScripts {
			// Only code of the caller runs here, so even a timer is theirs.
			nav.ByCaller = true
		}
		return nil
	})
	return nav, err
}

// WithVM gives fn exclusive use of the VM, without the consequences that Run
// handles. fn must not call WithVM or Run.
func (p *Page) WithVM(fn func(*js.VM) error) error {
	p.vmMu.Lock()
	defer p.vmMu.Unlock()
	if p.IsClosed() {
		return ErrPageClosed
	}
	return fn(p.VM())
}
