package js

import (
	"strings"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
)

// ValidationError is returned when a form is not submitted because its fields
// do not meet the constraints of the page, such as required or pattern.
type ValidationError struct {
	Fields []InvalidField
}

// InvalidField says what is wrong with one field.
type InvalidField struct {
	Selector string // for example input[name="email"]
	Message  string
}

// Error implements the error interface.
func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Selector + ": " + f.Message
	}
	return "form not submitted, fields are invalid:\n" + strings.Join(parts, "\n")
}

// submitting runs a user action that may submit a form, and reports the
// invalid fields if they prevented that.
func (b *docBinder) submitting(action func()) error {
	b.invalid = nil
	action()
	if len(b.invalid) == 0 || b.vm.pendingNav != nil {
		return nil
	}
	return &ValidationError{Fields: b.invalid}
}

// validateForm checks the fields of a form, unless the page turned that off.
// It fires an invalid event for each field with a problem.
func (b *docBinder) validateForm(form, submitter *dom.Element) bool {
	if form.HasAttribute("novalidate") || (submitter != nil && submitter.HasAttribute("formnovalidate")) {
		return true
	}
	b.invalid = nil
	valid := true
	reported := make(map[string]bool)
	for _, el := range b.formControls(form) {
		found := b.checkValidity(el)
		if len(found) == 0 {
			continue
		}
		valid = false
		// The buttons of a radio group share their problem.
		selector := describeControl(el)
		if inputType(el) != "radio" || !reported[selector] {
			b.invalid = append(b.invalid, InvalidField{Selector: selector, Message: found[0].message})
		}
		reported[selector] = true
	}
	return valid
}

// checkValidity returns the problems of a control and fires an invalid event
// if there are any.
func (b *docBinder) checkValidity(el *dom.Element) []problem {
	found := b.problems(el)
	if len(found) > 0 {
		b.dispatchEvent(el, b.newEvent("invalid", false, true))
	}
	return found
}

func describeControl(el *dom.Element) string {
	if name := el.GetAttribute("name"); name != "" {
		return el.LocalName() + `[name="` + name + `"]`
	}
	if id := el.Id(); id != "" {
		return el.LocalName() + "#" + id
	}
	return el.LocalName()
}

var validityStates = []string{
	"valueMissing", "typeMismatch", "patternMismatch", "tooLong", "tooShort",
	"rangeUnderflow", "rangeOverflow", "stepMismatch", "badInput", "customError",
}

// addValidationProperties adds the constraint validation API to a control.
func (b *docBinder) addValidationProperties(obj *goja.Object, el *dom.Element) {
	rt := b.vm.runtime
	getter := func(name string, get func() interface{}) {
		_ = obj.DefineAccessorProperty(name, rt.ToValue(func(goja.FunctionCall) goja.Value { return rt.ToValue(get()) }),
			nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	}
	getter("willValidate", func() interface{} { return b.validates(el) })
	getter("validity", func() interface{} {
		found := b.problems(el)
		state := rt.NewObject()
		for _, name := range validityStates {
			_ = state.Set(name, false)
		}
		for _, p := range found {
			_ = state.Set(p.kind, true)
		}
		_ = state.Set("valid", len(found) == 0)
		return state
	})
	getter("validationMessage", func() interface{} {
		if found := b.problems(el); len(found) > 0 {
			return found[0].message
		}
		return ""
	})
	check := func(goja.FunctionCall) goja.Value { return rt.ToValue(len(b.checkValidity(el)) == 0) }
	_ = obj.Set("checkValidity", check)
	_ = obj.Set("reportValidity", check)
	_ = obj.Set("setCustomValidity", func(call goja.FunctionCall) goja.Value {
		b.edits(el).custom = call.Argument(0).String()
		return goja.Undefined()
	})
}

// addFormValidation adds the constraint validation API to a form.
func (b *docBinder) addFormValidation(obj *goja.Object, form *dom.Element) {
	check := func(goja.FunctionCall) goja.Value {
		valid := true
		for _, el := range b.formControls(form) {
			valid = len(b.checkValidity(el)) == 0 && valid
		}
		return b.vm.runtime.ToValue(valid)
	}
	_ = obj.Set("checkValidity", check)
	_ = obj.Set("reportValidity", check)
}
