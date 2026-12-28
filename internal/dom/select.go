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

// OptionText returns the text of an <option> as a browser shows it.
func OptionText(opt *Element) string {
	return strings.Join(strings.Fields(opt.TextContent()), " ")
}

// SelectedText returns the texts of the chosen options, separated by commas.
func SelectedText(sel *Element) string {
	var texts []string
	for _, opt := range SelectedOptions(sel) {
		if text := OptionText(opt); text != "" {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, ", ")
}

// SelectSummary stands in for the options of a <select> in text output, where
// a list of countries would take more room than the content of the page.
func SelectSummary(sel *Element) string {
	count := fmt.Sprintf("%d options", len(Options(sel)))
	if text := SelectedText(sel); text != "" {
		return fmt.Sprintf("[select: %s (%s)]", text, count)
	}
	return fmt.Sprintf("[select: %s]", count)
}
