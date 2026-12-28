package dom

import (
	"fmt"
	"strings"
)

// Options returns the options of a <select>, including those in groups.
func Options(sel *Element) []*Element {
	return appendOptions(nil, sel)
}

func appendOptions(options []*Element, n Node) []*Element {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if el, ok := c.(*Element); ok {
			if el.LocalName() == "option" {
				options = append(options, el)
			}
			options = appendOptions(options, el)
		}
	}
	return options
}

// SelectedOptions returns the chosen options. A drop-down with no explicit
// choice shows, and therefore submits, its first enabled option.
func SelectedOptions(sel *Element) []*Element {
	var selected []*Element
	var first *Element
	for _, opt := range Options(sel) {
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
		return []*Element{first}
	}
	return nil
}

// maxSelectedText limits what the chosen options add to an output, because a
// <select multiple> may have any number of them.
const maxSelectedText = 100

// SelectedText returns the texts of the chosen options for display, separated
// by commas. They are not the values that a form submits.
func SelectedText(sel *Element) string {
	var sb strings.Builder
	for _, opt := range SelectedOptions(sel) {
		text := CleanTextLine(opt, LineOptions{MaxLen: maxSelectedText})
		if text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(text)
		if sb.Len() > maxSelectedText {
			break
		}
	}
	return Truncate(sb.String(), maxSelectedText)
}

// SelectSummary stands in for the options of a <select> in text output, where
// a list of countries would take more room than the content of the page. It is
// empty for a <select> without options. ok is false if the summary would hide
// other content, which then has to be written as it is.
func SelectSummary(sel *Element) (summary string, ok bool) {
	if holdsMoreThanOptions(sel) {
		return "", false
	}
	options := len(Options(sel))
	if options == 0 {
		return "", true
	}
	count := fmt.Sprintf("%d options", options)
	if text := SelectedText(sel); text != "" {
		return fmt.Sprintf("[select: %s (%s)]", text, count), true
	}
	return fmt.Sprintf("[select: %s]", count), true
}

// holdsMoreThanOptions reports whether a <select> has content that does not
// belong there. If its end tag is missing, the parser puts what follows, often
// the rest of the page, into the <select> or its last option. Plain text after
// the last option cannot be told from the text of the option.
func holdsMoreThanOptions(sel *Element) bool {
	options := false
	for c := sel.FirstChild(); c != nil; c = c.NextSibling() {
		switch v := c.(type) {
		case *Text:
			if strings.TrimSpace(v.Data) != "" {
				return true
			}
		case *Element:
			switch v.LocalName() {
			case "option", "optgroup":
				options = true
			case "button": // shows the choice of a styled <select>
				if options {
					return true
				}
			case "hr", "script", "template":
			default:
				return true
			}
			if holdsMoreThanLabel(v) {
				return true
			}
		}
	}
	return false
}

// labelTags are the elements that an option is expected to hold.
var labelTags = map[string]bool{
	"option": true, "legend": true, "selectedcontent": true, "span": true,
	"b": true, "i": true, "em": true, "strong": true, "small": true,
	"img": true, "svg": true, "script": true, "template": true, "hr": true,
}

func holdsMoreThanLabel(n Node) bool {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		el, ok := c.(*Element)
		if !ok || el.LocalName() == "svg" {
			continue
		}
		if !labelTags[el.LocalName()] || holdsMoreThanLabel(el) {
			return true
		}
	}
	return false
}
