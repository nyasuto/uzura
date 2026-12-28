package js

import (
	"fmt"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/nyasuto/uzura/internal/dom"
)

// controlEdits is what a control does not show in its attributes, because the
// current value is kept in the value attribute.
type controlEdits struct {
	initial string // value attribute as the page wrote it
	byUser  bool   // the last change was made through Fill
	custom  string // message set with setCustomValidity
}

// edits returns the record of el, which is created if needed.
func (b *docBinder) edits(el *dom.Element) *controlEdits {
	e := b.edited[el]
	if e == nil {
		e = &controlEdits{initial: el.GetAttribute("value")}
		b.edited[el] = e
	}
	return e
}

// setValue changes the value of a control. byUser tells typing from scripts,
// which some constraints treat differently.
func (b *docBinder) setValue(el *dom.Element, value string, byUser bool) bool {
	b.edits(el).byUser = byUser
	return setControlValue(el, value)
}

// problem is a constraint that a control violates.
type problem struct {
	kind    string // member of ValidityState
	message string
}

// validates reports whether the constraints of el are checked at all.
func (b *docBinder) validates(el *dom.Element) bool {
	if isDisabled(el) || closestElement(el, "datalist") != nil {
		return false
	}
	switch el.LocalName() {
	case "select":
		return true
	case "button":
		return isSubmitButton(el)
	case "textarea":
		return !el.HasAttribute("readonly")
	case "input":
		switch inputType(el) {
		case "hidden", "reset", "button":
			return false
		}
		return !el.HasAttribute("readonly")
	}
	return false
}

// problems lists the constraints that el violates, the most basic one first.
func (b *docBinder) problems(el *dom.Element) []problem {
	if !b.validates(el) {
		return nil
	}
	var found []problem
	if e := b.edited[el]; e != nil && e.custom != "" {
		found = append(found, problem{"customError", e.custom})
	}
	switch el.LocalName() {
	case "select":
		if el.HasAttribute("required") && !hasChoice(el) {
			found = append(found, problem{"valueMissing", "Please select an item in the list."})
		}
		return found
	case "textarea":
		value := strings.ReplaceAll(controlValue(el), "\r\n", "\n")
		if value == "" && el.HasAttribute("required") {
			return append(found, problem{"valueMissing", "Please fill out this field."})
		}
		return append(found, b.lengthProblems(el, value)...)
	case "input":
		return append(found, b.inputProblems(el)...)
	}
	return found
}

func (b *docBinder) inputProblems(el *dom.Element) []problem {
	kind, value, required := inputType(el), controlValue(el), el.HasAttribute("required")
	missing := func(message string) []problem { return []problem{{"valueMissing", message}} }
	switch kind {
	case "submit", "image", "range", "color":
		return nil
	case "checkbox":
		if required && !el.HasAttribute("checked") {
			return missing("Please check this box if you want to proceed.")
		}
		return nil
	case "radio":
		if b.radioMissing(el) {
			return missing("Please select one of these options.")
		}
		return nil
	case "file":
		if required {
			return missing("Please select a file.")
		}
		return nil
	}

	var found []problem
	if format, ok := valueFormats[kind]; ok && value != "" && !format.valid(value) {
		// A browser drops such a value when it comes from the page.
		if e := b.edited[el]; e != nil && e.byUser {
			return []problem{{"badInput", "Please enter a valid value, such as " + format.example + "."}}
		}
		value = ""
	}
	if value == "" {
		if required {
			return missing("Please fill out this field.")
		}
		return nil
	}

	switch kind {
	case "email":
		for _, address := range emails(el, value) {
			if !isEmail(address) {
				found = append(found, problem{"typeMismatch", "Please enter an email address."})
				break
			}
		}
	case "url":
		if u, err := url.Parse(strings.TrimSpace(value)); err != nil || u.Scheme == "" || (u.Host == "" && u.Opaque == "") {
			found = append(found, problem{"typeMismatch", "Please enter a URL."})
		}
	}
	if _, ok := valueFormats[kind]; ok {
		return append(found, b.rangeProblems(el, kind, value)...)
	}
	if pattern := el.GetAttribute("pattern"); pattern != "" {
		for _, v := range emails(el, value) {
			if !matchesPattern(pattern, v) {
				message := "Please match the requested format."
				if title := strings.TrimSpace(el.GetAttribute("title")); title != "" {
					message += " " + title
				}
				found = append(found, problem{"patternMismatch", message})
				break
			}
		}
	}
	return append(found, b.lengthProblems(el, value)...)
}

// lengthProblems checks minlength and maxlength, which only limit typing.
func (b *docBinder) lengthProblems(el *dom.Element, value string) []problem {
	if e := b.edited[el]; value == "" || e == nil || !e.byUser {
		return nil
	}
	length := len(utf16.Encode([]rune(value)))
	if limit, err := strconv.Atoi(el.GetAttribute("minlength")); err == nil && length < limit {
		return []problem{{"tooShort", fmt.Sprintf("Please use at least %d characters (you are using %d).", limit, length)}}
	}
	if limit, err := strconv.Atoi(el.GetAttribute("maxlength")); err == nil && limit >= 0 && length > limit {
		return []problem{{"tooLong", fmt.Sprintf("Please use at most %d characters (you are using %d).", limit, length)}}
	}
	return nil
}

// rangeProblems checks min, max and step.
func (b *docBinder) rangeProblems(el *dom.Element, kind, value string) []problem {
	low, high := el.GetAttribute("min"), el.GetAttribute("max")
	format := valueFormats[kind]
	if format.valid(low) && format.less(value, low) {
		return []problem{{"rangeUnderflow", "Value must be " + low + " or " + format.after + "."}}
	}
	if format.valid(high) && format.less(high, value) {
		return []problem{{"rangeOverflow", "Value must be " + high + " or " + format.before + "."}}
	}
	if kind != "number" {
		return nil
	}

	step, base := big.NewRat(1, 1), new(big.Rat)
	if raw := strings.ToLower(strings.TrimSpace(el.GetAttribute("step"))); raw == "any" {
		return nil
	} else if s := parseNumber(raw); s != nil && s.Sign() > 0 {
		step = s
	}
	initial := el.GetAttribute("value")
	if e := b.edited[el]; e != nil {
		initial = e.initial
	}
	for _, raw := range []string{low, initial} {
		if n := parseNumber(raw); n != nil {
			base = n
			break
		}
	}
	steps := new(big.Rat).Quo(new(big.Rat).Sub(parseNumber(value), base), step)
	if !steps.IsInt() {
		return []problem{{"stepMismatch", fmt.Sprintf("Please enter a valid value: %s plus a multiple of %s.", decimal(base), decimal(step))}}
	}
	return nil
}

// hasChoice reports whether an option other than a placeholder is selected.
// Only an empty first option of a drop-down counts as a placeholder.
func hasChoice(sel *dom.Element) bool {
	size, _ := strconv.Atoi(sel.GetAttribute("size"))
	all := options(sel)
	for _, opt := range selectedOptions(sel) {
		placeholder := opt == all[0] && controlValue(opt) == "" && opt.ParentNode() == dom.Node(sel) &&
			!sel.HasAttribute("multiple") && size <= 1
		if !placeholder {
			return true
		}
	}
	return false
}

// radioMissing reports whether a choice is required in the group of el but
// none is made.
func (b *docBinder) radioMissing(el *dom.Element) bool {
	required, checked := false, false
	for _, o := range b.radioGroup(el) {
		required = required || o.HasAttribute("required")
		checked = checked || o.HasAttribute("checked")
	}
	return required && !checked
}

// radioGroup returns the radio buttons that exclude each other, el included.
func (b *docBinder) radioGroup(el *dom.Element) []*dom.Element {
	name := el.GetAttribute("name")
	if name == "" {
		return []*dom.Element{el}
	}
	form := b.formOwner(el)
	var group []*dom.Element
	walkElements(b.doc, func(o *dom.Element) {
		if o.LocalName() == "input" && inputType(o) == "radio" && o.GetAttribute("name") == name && b.formOwner(o) == form {
			group = append(group, o)
		}
	})
	return group
}
