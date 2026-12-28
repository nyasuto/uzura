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
			return strings.Join(strings.Fields(el.TextContent()), " ")
		}
	case "select":
		if selected := selectedOptions(el); len(selected) > 0 {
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
	for _, opt := range options(el) {
		match := !found && controlValue(opt) == value
		setBoolAttribute(opt, "selected", match)
		found = found || match
	}
	return found
}

func options(sel *dom.Element) []*dom.Element {
	var result []*dom.Element
	walkElements(sel, func(el *dom.Element) {
		if el.LocalName() == "option" {
			result = append(result, el)
		}
	})
	return result
}

// selectedOptions returns the chosen options. A drop-down with no explicit
// choice shows, and therefore submits, its first enabled option.
func selectedOptions(sel *dom.Element) []*dom.Element {
	var selected []*dom.Element
	var first *dom.Element
	for _, opt := range options(sel) {
		if opt.HasAttribute("selected") {
			selected = append(selected, opt)
		}
		if first == nil && !opt.HasAttribute("disabled") {
			first = opt
		}
	}
	if sel.HasAttribute("multiple") {
		return selected
	}
	if len(selected) > 0 {
		return selected[len(selected)-1:]
	}
	if first != nil {
		return []*dom.Element{first}
	}
	return nil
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
