package js

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

var (
	// ErrDisabled is returned when the user could not operate the element.
	ErrDisabled = errors.New("element is disabled")
	// ErrNotFillable is returned when an element does not take a value from the user.
	ErrNotFillable = errors.New("only text fields and select can be filled in; click a checkbox or a radio button")
	// ErrNoForm is returned when an element does not belong to a form.
	ErrNoForm = errors.New("element does not belong to a form")
	// ErrNoOption is returned when a select has no option with the value.
	ErrNoOption = errors.New("no option with that value")

	errNoDocument = errors.New("no document is bound to the VM")
)

// Click clicks el as a user would: listeners run, then links, buttons, labels
// and checkboxes do what they normally do. If that leads to another page, the
// request is available from TakeNavigation. If invalid fields keep a form from
// being submitted, the error is a *ValidationError.
func (vm *VM) Click(ctx context.Context, el *dom.Element) error {
	defer vm.beginUserAction()()
	return vm.act(ctx, func(b *docBinder) error {
		if isDisabled(el) {
			return ErrDisabled
		}
		return b.submitting(func() { b.click(el) })
	})
}

// Fill sets the value of a form control and fires input and change events.
func (vm *VM) Fill(ctx context.Context, el *dom.Element, value string) error {
	return vm.act(ctx, func(b *docBinder) error {
		if isDisabled(el) {
			return ErrDisabled
		}
		if !isFillable(el) {
			return ErrNotFillable
		}
		if el.LocalName() == "select" {
			before := dom.SelectedOptions(el)
			if !setControlValue(el, value) {
				for _, opt := range before {
					setBoolAttribute(opt, "selected", true)
				}
				return fmt.Errorf("%w: %q", ErrNoOption, value)
			}
		} else {
			b.setValue(el, value, true)
		}
		b.fireChange(el)
		return nil
	})
}

// Submit submits the form that el is, or belongs to, like pressing Enter.
// It fails with a *ValidationError if fields of the form are invalid.
func (vm *VM) Submit(ctx context.Context, el *dom.Element) error {
	defer vm.beginUserAction()()
	return vm.act(ctx, func(b *docBinder) error {
		form := el
		if el.LocalName() != "form" {
			form = b.formOwner(el)
		}
		if form == nil {
			return ErrNoForm
		}
		// Enter presses the form's first submit button, if there is one.
		for _, c := range b.formControls(form) {
			if isSubmitButton(c) {
				if isDisabled(c) {
					return ErrDisabled
				}
				return b.submitting(func() { b.click(c) })
			}
		}
		return b.submitting(func() { b.requestSubmit(form, nil) })
	})
}

// beginUserAction marks the navigations requested until the returned function
// is called as wanted by the caller. Timers that run later do not count.
func (vm *VM) beginUserAction() (end func()) {
	vm.userAction = true
	return func() { vm.userAction = false }
}

func (vm *VM) act(ctx context.Context, fn func(*docBinder) error) error {
	if vm.binder == nil {
		return errNoDocument
	}
	return vm.guard(ctx, func() error { return fn(vm.binder) })
}

func (b *docBinder) fireChange(el *dom.Element) {
	b.dispatchEvent(el, b.newEvent("input", true, false))
	b.dispatchEvent(el, b.newEvent("change", true, false))
}

func isSubmitButton(el *dom.Element) bool {
	switch el.LocalName() {
	case "button":
		t := inputType(el)
		return t != "button" && t != "reset"
	case "input":
		t := inputType(el)
		return t == "submit" || t == "image"
	}
	return false
}

func (b *docBinder) click(el *dom.Element) {
	if isDisabled(el) || b.clicking[el] {
		return // clicking again from its own handler does nothing
	}
	b.clicking[el] = true
	defer delete(b.clicking, el)

	// A checkbox changes before its listeners run, and back if they cancel.
	undo, toggled := b.toggle(el)
	if !b.dispatchEvent(el, b.newEvent("click", true, true)) {
		undo()
		return
	}
	if toggled {
		b.fireChange(el)
	}
	b.activate(el)
}

// toggle flips a checkbox or picks a radio button. It returns a function that
// restores the previous state and whether anything changed.
func (b *docBinder) toggle(el *dom.Element) (undo func(), changed bool) {
	if el.LocalName() != "input" {
		return func() {}, false
	}
	was := el.HasAttribute("checked")
	switch inputType(el) {
	case "checkbox":
		setBoolAttribute(el, "checked", !was)
		return func() { setBoolAttribute(el, "checked", was) }, true
	case "radio":
		if was {
			return func() {}, false
		}
		var previous []*dom.Element
		for _, o := range b.radioGroup(el) {
			if o.HasAttribute("checked") {
				previous = append(previous, o)
				o.RemoveAttribute("checked")
			}
		}
		el.SetAttribute("checked", "")
		return func() {
			el.RemoveAttribute("checked")
			for _, o := range previous {
				o.SetAttribute("checked", "")
			}
		}, true
	}
	return func() {}, false
}

// activate performs the default action of the nearest interactive element.
func (b *docBinder) activate(el *dom.Element) {
	for n := dom.Node(el); n != nil; n = n.ParentNode() {
		e, ok := n.(*dom.Element)
		if !ok {
			continue
		}
		switch e.LocalName() {
		case "a", "area":
			if e.HasAttribute("href") {
				b.follow(e.GetAttribute("href"))
				return
			}
		case "button", "input":
			if isSubmitButton(e) && !isDisabled(e) {
				if form := b.formOwner(e); form != nil {
					b.requestSubmit(form, e)
				}
			}
			return
		case "select", "textarea":
			return
		case "label":
			if control := b.labeledControl(e); control != nil {
				b.click(control)
			}
			return
		}
	}
}

func (b *docBinder) labeledControl(label *dom.Element) *dom.Element {
	if label.HasAttribute("for") {
		return b.doc.GetElementById(label.GetAttribute("for"))
	}
	var control *dom.Element
	walkElements(label, func(el *dom.Element) {
		switch el.LocalName() {
		case "input", "button", "select", "textarea":
			if control == nil && inputType(el) != "hidden" {
				control = el
			}
		}
	})
	return control
}

// follow navigates to a link target.
func (b *docBinder) follow(href string) {
	u, err := b.vm.ResolveURL(href)
	if err != nil {
		// A malformed link does nothing, but say why.
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(href)), "javascript:") {
			b.vm.ReportError(fmt.Errorf("link: %w", err))
		}
		return
	}
	b.vm.requestNavigation(&Navigation{Method: http.MethodGet, URL: u.String()})
}
