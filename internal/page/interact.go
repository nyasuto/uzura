package page

import (
	"context"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
)

// Click clicks el and, if that follows a link, submits a form or makes a
// script navigate, loads the new page. It reports whether that happened.
// After a navigation the elements of the old document are no longer usable.
func (p *Page) Click(ctx context.Context, el *dom.Element) (navigated bool, err error) {
	return p.act(ctx, func(vm *js.VM) error { return vm.Click(ctx, el) })
}

// Fill sets the value of a form control as a user would.
func (p *Page) Fill(ctx context.Context, el *dom.Element, value string) (navigated bool, err error) {
	return p.act(ctx, func(vm *js.VM) error { return vm.Fill(ctx, el, value) })
}

// Submit submits the form that el is or belongs to.
func (p *Page) Submit(ctx context.Context, el *dom.Element) (navigated bool, err error) {
	return p.act(ctx, func(vm *js.VM) error { return vm.Submit(ctx, el) })
}

// Evaluate runs a script in the page and then handles its consequences, such
// as setting location.href. The value is that of the script itself.
func (p *Page) Evaluate(ctx context.Context, script string) (value interface{}, navigated bool, err error) {
	navigated, err = p.act(ctx, func(vm *js.VM) error {
		var evalErr error
		value, evalErr = vm.EvalContext(ctx, script)
		return evalErr
	})
	return value, navigated, err
}

func (p *Page) act(ctx context.Context, action func(*js.VM) error) (navigated bool, err error) {
	if p.IsClosed() {
		return false, ErrPageClosed
	}
	vm := p.VM()
	if err := action(vm); err != nil {
		vm.TakeNavigation() // a failed action must not navigate later
		return false, err
	}
	if err := vm.RunTimers(ctx, settleTime); err != nil {
		return false, err
	}
	nav := vm.TakeNavigation()
	if nav == nil {
		return false, nil
	}
	if err := p.navigate(ctx, nav, p.URL()); err != nil {
		return false, err
	}
	return true, nil
}
