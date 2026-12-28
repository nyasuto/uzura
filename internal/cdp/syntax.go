package cdp

import (
	"errors"
	"regexp"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/js"
)

// goja cannot parse asynchronous generators. Puppeteer uses them in the helpers
// that it loads before it looks up an element, although it only iterates over
// plain lists there. Synchronous generators do the same for anything but
// promises, but may contain neither "for await" nor "await".
var asyncIteration = []struct {
	pattern *regexp.Regexp
	sync    string
}{
	{regexp.MustCompile(`\basync\s+function\s*\*`), "function*"},
	{regexp.MustCompile(`\basync\s*\*`), "*"},
	{regexp.MustCompile(`\bfor\s+await\s*\(`), "for("},
	{regexp.MustCompile(`\byield\s*\*\s*await\b`), "yield*"},
	{regexp.MustCompile(`\byield\s+await\b`), "yield"},
}

// evalSource runs a script sent by the client. Only a script that does not
// parse is tried again without asynchronous iteration.
func evalSource(vm *js.VM, src string) (goja.Value, error) {
	program, err := goja.Compile("", src, false)
	if err != nil {
		rewritten := src
		for _, r := range asyncIteration {
			rewritten = r.pattern.ReplaceAllString(rewritten, r.sync)
		}
		var retryErr error
		if program, retryErr = goja.Compile("", rewritten, false); retryErr != nil {
			return nil, err // about what the client wrote
		}
	}
	return vm.Runtime().RunProgram(program)
}

func isSyntaxError(err error) bool {
	var syntax *goja.CompilerSyntaxError
	return errors.As(err, &syntax)
}
