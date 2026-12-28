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
func (p *Page) Evaluate(ctx context.Context, script string) (text string, navigated bool, err error) {
	navigated, err = p.Run(ctx, SettleTime, func(vm *js.VM) error {
		var evalErr error
		text, evalErr = vm.EvalText(ctx, script)
		return evalErr
	})
	return text, navigated, err
}

// Run gives action exclusive use of the VM, lets timers that come due within
// settle run, and then performs the navigation that was asked for, if any. It
// reports whether that happened. If the scripts of the page wanted to go
// somewhere, or on from the new page, but could not, StrandedBy tells where.
// That is not an error. action must not call Run.
func (p *Page) Run(ctx context.Context, settle time.Duration, action func(*js.VM) error) (navigated bool, err error) {
	p.setStranded(nil) // that was about an earlier action
	nav, err := p.runInVM(ctx, settle, action)
	if err != nil || nav == nil {
		return false, err
	}
	// The VM is free while the new page loads: an interceptor may need it.
	return p.navigate(ctx, nav, p.URL())
}

func (p *Page) runInVM(ctx context.Context, settle time.Duration, action func(*js.VM) error) (nav *js.Navigation, err error) {
	err = p.WithVM(func(vm *js.VM) error {
		number := vm.BeginAction()
		actionErr := action(vm)
		if actionErr == nil {
			actionErr = vm.RunTimers(ctx, settle)
		}
		// Taken in any case: a failed action must not navigate later.
		nav = vm.TakeNavigation()
		if nav != nil && !p.enableScripts {
			// Only code of the caller runs here, so even a timer is theirs.
			nav.ByCaller = true
		}
		if ctx.Err() != nil {
			// Neither may the timers of an action that was cut off.
			vm.DropTimers(number)
		}
		return actionErr
	})
	if err != nil {
		return nil, err
	}
	return nav, nil
}

// WithVM gives fn exclusive use of the VM, without the consequences that Run
// handles. fn must not call WithVM or Run.
func (p *Page) WithVM(fn func(*js.VM) error) error {
	vm, err := p.lockVM()
	if err != nil {
		return err
	}
	defer vm.Unlock()
	return fn(vm)
}

func (p *Page) lockVM() (*js.VM, error) {
	for !p.IsClosed() {
		vm := p.VM()
		if vm.Lock() == nil {
			return vm, nil
		}
		// The page moved on in the meantime, so there is another VM.
	}
	return nil, ErrPageClosed
}
