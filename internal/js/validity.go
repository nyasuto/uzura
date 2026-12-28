package js

import (
	"fmt"
	"math/big"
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
	format, onScale := valueFormats[kind]
	if onScale && value != "" && format.parse(value) == nil {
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
		if !isURL(value) {
			found = append(found, problem{"typeMismatch", "Please enter a URL."})
		}
	}
	if onScale {
		return b.rangeProblems(el, format, value)
	}
	if pattern := el.GetAttribute("pattern"); pattern != "" {
		for _, v := range emails(el, value) {
			if !b.patterns.matches(pattern, v) {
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

// rangeProblems checks min, max and step for a value that format can parse.
func (b *docBinder) rangeProblems(el *dom.Element, format valueFormat, text string) []problem {
	minText, maxText := el.GetAttribute("min"), el.GetAttribute("max")
	value, low, high := format.parse(text), format.parse(minText), format.parse(maxText)
	tooLow := low != nil && value.Cmp(low) < 0
	tooHigh := high != nil && value.Cmp(high) > 0
	switch {
	case format.periodic && low != nil && high != nil && low.Cmp(high) > 0:
		if tooLow && tooHigh {
			message := fmt.Sprintf("Value must be %s or %s, or %s or %s.", minText, format.after, maxText, format.before)
			return []problem{{"rangeUnderflow", message}, {"rangeOverflow", message}}
		}
	case tooLow:
		return []problem{{"rangeUnderflow", "Value must be " + minText + " or " + format.after + "."}}
	case tooHigh:
		return []problem{{"rangeOverflow", "Value must be " + maxText + " or " + format.before + "."}}
	}
	return b.stepProblems(el, format, value)
}

// stepProblems checks step, which is counted from min or else from the value
// that the page wrote.
func (b *docBinder) stepProblems(el *dom.Element, format valueFormat, value *big.Rat) []problem {
	stepText := strings.TrimSpace(el.GetAttribute("step"))
	if strings.EqualFold(stepText, "any") {
		return nil
	}
	step := parseNumber(stepText)
	if step == nil || step.Sign() <= 0 {
		step, stepText = big.NewRat(format.step, 1), strconv.FormatInt(format.step, 10)
	}
	initial := el.GetAttribute("value")
	if e := b.edited[el]; e != nil {
		initial = e.initial
	}
	base := format.origin
	for _, text := range []string{el.GetAttribute("min"), initial} {
		if format.parse(text) != nil {
			base = text
			break
		}
	}
	distance := new(big.Rat).Sub(value, format.parse(base))
	if !distance.Quo(distance, step).IsInt() {
		return []problem{{"stepMismatch", fmt.Sprintf("Please enter a valid value: %s plus a multiple of %s%s.", base, stepText, format.unit)}}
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
