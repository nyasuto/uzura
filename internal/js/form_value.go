package js

import (
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

// controlValue returns the current value of a form control or option.
func controlValue(el *dom.Element) string {
	switch el.LocalName() {
	case "textarea":
		// A value set by the user or a script is kept in the attribute.
		if !el.HasAttribute("value") {
			return el.TextContent()
		}
	case "option":
		if !el.HasAttribute("value") {
			// This is what the form submits. dom.CleanTextLine is for display:
			// it leaves out hidden text and may cut the rest.
			return strings.Join(strings.Fields(el.TextContent()), " ")
		}
	case "select":
		if selected := dom.SelectedOptions(el); len(selected) > 0 {
			return controlValue(selected[0])
		}
		return ""
	case "input":
		if t := inputType(el); (t == "checkbox" || t == "radio") && !el.HasAttribute("value") {
			return "on"
		}
		if value := el.GetAttribute("value"); inputType(el) == "datetime-local" && parseDateTime(value) != nil {
			// Both separators are valid, but only this one is sent.
			return strings.Replace(value, " ", "T", 1)
		}
	}
	return el.GetAttribute("value")
}

// setControlValue changes the value of a form control. It reports false when
// a select has no option with that value; nothing stays selected then.
func setControlValue(el *dom.Element, value string) bool {
	if el.LocalName() != "select" {
		el.SetAttribute("value", value)
		return true
	}
	found := false
	for _, opt := range dom.Options(el) {
		match := !found && controlValue(opt) == value
		setBoolAttribute(opt, "selected", match)
		found = found || match
	}
	return found
}

func inputType(el *dom.Element) string {
	if t := strings.ToLower(strings.TrimSpace(el.GetAttribute("type"))); t != "" {
		return t
	}
	if el.LocalName() == "button" {
		return "submit"
	}
	return "text"
}

// isFillable reports whether el has a value that is entered or chosen. That of a
// checkbox or a button is up to the page: it is what the form sends if it is
// used. Hidden and readonly fields count, because the script that would set them
// often does not run here.
func isFillable(el *dom.Element) bool {
	switch el.LocalName() {
	case "select", "textarea":
		return true
	case "input":
		switch inputType(el) {
		case "checkbox", "radio", "file", "submit", "image", "reset", "button":
			return false
		}
		return true
	}
	return false
}

func setBoolAttribute(el *dom.Element, name string, on bool) {
	if on {
		el.SetAttribute(name, "")
	} else {
		el.RemoveAttribute(name)
	}
}

// isDisabled reports whether a control is disabled, directly or by a fieldset.
func isDisabled(el *dom.Element) bool {
	switch el.LocalName() {
	case "input", "button", "select", "textarea":
	default:
		return false
	}
	if el.HasAttribute("disabled") {
		return true
	}
	for n := el.ParentNode(); n != nil; n = n.ParentNode() {
		if p, ok := n.(*dom.Element); ok && p.LocalName() == "fieldset" && p.HasAttribute("disabled") {
			return true
		}
	}
	return false
}

// closestElement returns el or its nearest ancestor with the given tag name.
func closestElement(el *dom.Element, name string) *dom.Element {
	for n := dom.Node(el); n != nil; n = n.ParentNode() {
		if e, ok := n.(*dom.Element); ok && e.LocalName() == name {
			return e
		}
	}
	return nil
}

// walkElements visits the element descendants of n in document order.
func walkElements(n dom.Node, visit func(*dom.Element)) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if el, ok := c.(*dom.Element); ok {
			visit(el)
			walkElements(el, visit)
		}
	}
}
