package js

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dlclark/regexp2/v2"
)

const (
	maxPatternLength = 1000 // compiling takes time that grows with its cube
	// maxPatternTime limits one match, and patternBudget all that a document
	// can make us do. Go code cannot be interrupted like the scripts of a page.
	maxPatternTime = 500 * time.Millisecond
	patternBudget  = 2 * time.Second
)

// The regular expressions of scripts go through the same package. The runtime
// cannot be interrupted during a match, so one that backtracks for ever would
// keep its page, and whoever waits for it, busy for good. With this, it throws.
func init() { regexp2.DefaultMatchTimeout = 2 * time.Second }

// patternChecker checks values against the pattern attributes of a document.
// The page controls these, and they can backtrack for ever, so there are
// limits. A pattern beyond them is ignored, like one that is not valid: the
// server still checks what it gets, but a refused form cannot be sent at all.
type patternChecker struct {
	spent time.Duration
}

// matches reports whether all values, of which the page can write many,
// match pattern.
func (c *patternChecker) matches(pattern string, values []string) bool {
	if c.spent >= patternBudget || len(pattern) > maxPatternLength {
		return true
	}
	start, before := time.Now(), c.spent
	defer func() { c.spent = before + time.Since(start) }()
	if !isPatternSyntax(pattern) {
		return true
	}

	// This has to be the engine that runs the regular expressions of scripts:
	// the one of Go also accepts most patterns, but \s and others mean
	// something else there.
	re, err := regexp2.Compile("^(?:"+pattern+")$", regexp2.ECMAScript|regexp2.Unicode)
	if err != nil {
		return true
	}
	for _, value := range values {
		left := patternBudget - before - time.Since(start)
		if left <= 0 {
			break
		}
		re.MatchTimeout = min(maxPatternTime, left)
		if ok, err := re.MatchString(value); err == nil && !ok {
			return false
		}
	}
	return true
}

// The parts of a regular expression with the v flag, which browsers use for
// pattern attributes.
const (
	patternSet    = `\\[dDwWsS]|\\[pP]\{[^{}]+\}`
	patternEscape = `\\(?:[fnrtv0^$\\.*+?()\[\]{}|/]|x[0-9a-fA-F]{2}|u[0-9a-fA-F]{4}|u\{[0-9a-fA-F]+\}|c[a-zA-Z])`
	patternInList = `(?:[^()\[\]{}/\-|\\]|` + patternEscape + `|\\[b&\-!#%,:;<=>@` + "`" + `~])`
	patternList   = `\[(?:` + patternSet + `|` + patternInList + `(?:-` + patternInList + `)?)*\]`
	patternOpen   = `\((?:\?(?:[:=!]|<[=!]|<[\p{L}$_][\p{L}\p{N}$_]*>))?`
	patternRepeat = `\{\d+(?:,\d*)?\}`
	patternOther  = `\\[bB]|\\[1-9]\d*|\\k<[^<>]+>|[^()\[\]{}\\]`
)

var (
	patternPart = regexp.MustCompile(`^(?:` + strings.Join([]string{patternSet, patternEscape, patternList, patternOpen,
		`\)`, patternRepeat, patternOther}, "|") + `)`)
	patternEscaped = regexp.MustCompile(`(?s)\\.`)
	// Two of the same in a list are reserved for operators such as &&.
	patternOperator = regexp.MustCompile(`&&|!!|##|\$\$|%%|\*\*|\+\+|,,|\.\.|::|;;|<<|==|>>|\?\?|@@|\^\^|` + "``|~~")
)

// isPatternSyntax reports whether p is a regular expression with the v flag.
// The regexp2 package does not know that flag and accepts more, for example
// [\w.-] and \d\-\d, which browsers ignore because - is not in its place. What
// only the v flag allows, like [\w--\d], is not supported and counts as wrong.
func isPatternSyntax(p string) bool {
	depth, groups, highest := 0, 0, 0 // highest is the last group that \1 and so on refer to
	for p != "" {
		if strings.HasPrefix(p, "[^") {
			p = "[" + p[2:] // what the list may contain is the same
		}
		part := patternPart.FindString(p)
		if part == "" {
			return false
		}
		p = p[len(part):]
		switch part[0] {
		case '\\':
			if n, err := strconv.Atoi(part[1:]); err == nil {
				highest = max(highest, n)
				if n == 0 && p != "" && p[0] >= '0' && p[0] <= '9' {
					return false
				}
			} else if errors.Is(err, strconv.ErrRange) {
				return false
			}
		case '(':
			depth++
			if part == "(" && strings.HasPrefix(p, "?") {
				return false
			}
			if part == "(" || strings.HasSuffix(part, ">") {
				groups++
			}
		case ')':
			depth--
			if depth < 0 {
				return false
			}
		case '[':
			list := patternEscaped.ReplaceAllString(part[1:], "-")
			if patternOperator.MatchString(list) {
				return false
			}
		}
	}
	return depth == 0 && highest <= groups
}
