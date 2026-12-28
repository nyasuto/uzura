package js

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"
)

// goja does not know ES modules. esbuild rewrites each module to a CommonJS
// function, which keeps live bindings and import cycles working, and lowers
// syntax that goja does not have.

// compiledModule is a module that is ready to run.
type compiledModule struct {
	program *goja.Program // evaluates to function(module, exports, require, __meta)
	static  []string      // URLs that must be loaded before it runs
}

// moduleHead matches one import statement at the start of minified code.
var moduleHead = regexp.MustCompile(`^import\b[^"]*"(?:[^"\\]|\\.)*"(?:with\{[^}]*\})?;?\s*`)

// moduleTail matches the export statement that esbuild puts at the end.
var moduleTail = regexp.MustCompile(`export\{[^{}]*\};?\s*$`)

const topLevelAwaitError = "Top-level await"

// compileModule compiles the source of the module at url. resolve finds the
// URL for an import. Only an entry module, which no other module waits for, may
// use top-level await.
func compileModule(url, src string, entry bool, resolve func(spec string) (string, error)) (*compiledModule, error) {
	m := &compiledModule{}
	imports := api.Plugin{Name: "uzura", Setup: func(build api.PluginBuild) {
		// Every import is handled here, so esbuild never looks for files.
		build.OnResolve(api.OnResolveOptions{Filter: ".*"}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			target, err := resolve(args.Path)
			if err != nil {
				if args.Kind == api.ResolveJSImportStatement {
					return api.OnResolveResult{}, err
				}
				// Fails when it is reached, as in a browser.
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			}
			if args.Kind == api.ResolveJSImportStatement {
				m.static = append(m.static, target)
			}
			return api.OnResolveResult{Path: target, External: true, SideEffects: api.SideEffectsTrue}, nil
		})
	}}
	code, err := transformModule(url, src, api.FormatCommonJS, imports)
	if entry && err != nil && strings.Contains(err.Error(), topLevelAwaitError) {
		if src, err = deferBody(url, src, imports); err == nil {
			m.static = nil
			code, err = transformModule(url, src, api.FormatCommonJS, imports)
		}
	}
	if err != nil {
		return nil, err
	}
	m.program, err = goja.Compile(url, "(function (module, exports, require, __meta) {"+code+"\n})", true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return m, nil
}

// deferBody moves the code of a module into an async function, behind its
// imports. That makes await legal in it, but its exports are lost.
func deferBody(url, src string, imports api.Plugin) (string, error) {
	code, err := transformModule(url, src, api.FormatESModule, imports)
	if err != nil {
		return "", err
	}
	head := ""
	for {
		stmt := moduleHead.FindString(code)
		if stmt == "" {
			break
		}
		head, code = head+stmt+"\n", code[len(stmt):]
	}
	return head + "(async () => {" + moduleTail.ReplaceAllString(code, "") + "\n})().catch(import.meta.fail);", nil
}

func transformModule(url, src string, format api.Format, imports api.Plugin) (string, error) {
	options := api.BuildOptions{
		Stdin:         &api.StdinOptions{Contents: src, Sourcefile: url, Loader: api.LoaderJS},
		Bundle:        true,
		Format:        format,
		Platform:      api.PlatformBrowser,
		TreeShaking:   api.TreeShakingFalse,
		LegalComments: api.LegalCommentsNone,
		LogLevel:      api.LogLevelSilent,
		TsconfigRaw:   "{}",
		Plugins:       []api.Plugin{imports},
	}
	if format == api.FormatCommonJS {
		options.Target = api.ES2017
		options.Supported = map[string]bool{"dynamic-import": false, "bigint": true}
		options.Define = map[string]string{"import.meta": "__meta"}
	} else {
		options.Target = api.ESNext
		options.MinifyWhitespace = true
	}
	result := api.Build(options)
	if len(result.Errors) > 0 {
		e := result.Errors[0]
		if e.Location != nil {
			return "", fmt.Errorf("%s:%d: %s", url, e.Location.Line, e.Text)
		}
		return "", fmt.Errorf("%s: %s", url, e.Text)
	}
	if len(result.OutputFiles) != 1 {
		return "", errors.New("module compiler returned no code")
	}
	return string(result.OutputFiles[0].Contents), nil
}
