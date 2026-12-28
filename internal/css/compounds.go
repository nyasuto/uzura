package css

import "strings"

// Compounds returns the compound selectors, such as `li.item`, that the
// combinators of a complex selector join. It returns nil for a list of
// selectors. It only looks for the ends of the parts, so each one can still be
// invalid.
func Compounds(selector string) []string {
	var parts []string
	start := -1 // of the current part
	depth := 0  // of brackets
	var quote byte
	for i := 0; i < len(selector); i++ {
		c := selector[i]
		separates := quote == 0 && depth == 0 && strings.IndexByte(" \t\n\r\f>+~", c) >= 0
		if separates {
			if start >= 0 {
				parts = append(parts, selector[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
		switch {
		case c == '\\':
			i = escapeEnd(selector, i)
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case c == ',' && depth == 0:
			return nil
		}
	}
	if start >= 0 {
		parts = append(parts, selector[start:])
	}
	return parts
}

// escapeEnd returns the index of the last byte of the escape that starts at i:
// a backslash with one character, or with up to six hexadecimal digits and a
// space that belongs to them.
func escapeEnd(s string, i int) int {
	digits := 0
	for digits < 6 && i+1+digits < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[i+1+digits]) >= 0 {
		digits++
	}
	if digits == 0 {
		return i + 1
	}
	end := i + digits
	if end+1 < len(s) && strings.IndexByte(" \t\n\r\f", s[end+1]) >= 0 {
		end++
	}
	return end
}
