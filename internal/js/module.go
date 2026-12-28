package js

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
)

const (
	// maxModules limits the modules of one document.
	maxModules = 2000
	// maxParallelModules limits how many modules are loaded at a time.
	maxParallelModules = 8
)

var (
	errNoLoader       = errors.New("no script loader")
	errTooManyModules = fmt.Errorf("more than %d modules", maxModules)
)

// moduleMap holds the modules of a document. Each URL is loaded and run once,
// also when it fails.
type moduleMap struct {
	vm      *VM
	load    ScriptLoader
	base    *url.URL // what bare addresses in the import map are relative to
	imports importMap

	mu      sync.Mutex // guards records, not the fields of a record
	records map[string]*moduleRecord
	slots   chan struct{}
}

type moduleRecord struct {
	url    string
	loaded chan struct{} // closed when code and err are set
	code   *compiledModule
	err    error

	// The fields below belong to the goroutine that owns the VM.
	started bool
	object  *goja.Object // CommonJS module object
	thrown  interface{}  // what the module threw while running
}

func newModuleMap(vm *VM, load ScriptLoader) *moduleMap {
	return &moduleMap{
		vm: vm, load: load, base: vm.baseURL(),
		records: make(map[string]*moduleRecord),
		slots:   make(chan struct{}, maxParallelModules),
	}
}

// readImportMap applies the first <script type="importmap"> of doc.
func (m *moduleMap) readImportMap(doc *dom.Document) (err error) {
	for _, s := range doc.GetElementsByTagName("script") {
		if strings.EqualFold(strings.TrimSpace(s.GetAttribute("type")), "importmap") {
			m.imports, err = parseImportMap(s.TextContent())
			break
		}
	}
	return err
}

// runExternal loads and runs the module at url, and what it imports.
func (m *moduleMap) runExternal(ctx context.Context, url string) error {
	return m.evaluate(m.fetch(ctx, url, true))
}

// runInline runs the module that is written in the page itself.
func (m *moduleMap) runInline(ctx context.Context, src string) error {
	rec := &moduleRecord{url: m.base.String(), loaded: make(chan struct{})}
	rec.code, rec.err = m.compile(rec.url, src, true)
	close(rec.loaded)
	if rec.err == nil {
		m.fetchImports(ctx, rec)
	}
	return m.evaluate(rec)
}

// evaluate waits for a module and runs it. The error is what it threw, if
// anything.
func (m *moduleMap) evaluate(rec *moduleRecord) error {
	run, _ := goja.AssertFunction(m.vm.runtime.ToValue(func(goja.FunctionCall) goja.Value { return m.run(rec) }))
	_, err := run(goja.Undefined())
	return err
}

// fetch returns the record of a module, and starts to load it and everything
// it imports if that has not happened yet.
func (m *moduleMap) fetch(ctx context.Context, url string, entry bool) *moduleRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.records[url]
	if rec != nil {
		return rec
	}
	rec = &moduleRecord{url: url, loaded: make(chan struct{})}
	m.records[url] = rec
	switch {
	case m.load == nil:
		rec.err = errNoLoader
	case len(m.records) > maxModules:
		rec.err = errTooManyModules
	default:
		go func() {
			defer close(rec.loaded)
			m.slots <- struct{}{}
			src, err := m.load(ctx, url)
			if err == nil {
				rec.code, err = m.compile(url, src, entry)
			}
			<-m.slots
			rec.err = err
			if err == nil {
				m.fetchImports(ctx, rec)
			}
		}()
		return rec
	}
	close(rec.loaded)
	return rec
}

// fetchImports starts to load the modules that rec imports, so that they load
// in parallel rather than one by one when it runs.
func (m *moduleMap) fetchImports(ctx context.Context, rec *moduleRecord) {
	for _, u := range rec.code.static {
		m.fetch(ctx, u, false)
	}
}

func (m *moduleMap) compile(url, src string, entry bool) (*compiledModule, error) {
	return compileModule(url, src, entry, func(spec string) (string, error) {
		return m.imports.resolve(spec, url, m.base)
	})
}

// run returns the exports of a module and runs it first if needed. It panics
// with a JavaScript value when the module cannot be used.
func (m *moduleMap) run(rec *moduleRecord) goja.Value {
	rt := m.vm.runtime
	<-rec.loaded // the loader stops when its context does
	if rec.err != nil {
		panic(rt.NewTypeError("module %s: %s", rec.url, rec.err.Error()))
	}
	if rec.thrown != nil {
		panic(rec.thrown)
	}
	if rec.started {
		return rec.object.Get("exports") // may be incomplete in a cycle
	}
	rec.started = true
	rec.object = rt.NewObject()
	exports := rt.NewObject()
	_ = rec.object.Set("exports", exports)

	defer func() {
		if r := recover(); r != nil {
			rec.thrown = r
			panic(r)
		}
	}()
	v, err := rt.RunProgram(rec.code.program)
	if err != nil {
		panic(err)
	}
	fn, _ := goja.AssertFunction(v)
	if _, err := fn(goja.Undefined(), rec.object, exports, rt.ToValue(m.require(rec.url)), m.meta(rec.url)); err != nil {
		panic(err)
	}
	return rec.object.Get("exports")
}

// require returns the function through which the module at from gets its
// imports. Static imports arrive as URLs; import() may pass anything.
func (m *moduleMap) require(from string) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		target, err := m.imports.resolve(call.Argument(0).String(), from, m.base)
		if err != nil {
			panic(m.vm.runtime.NewTypeError(err.Error()))
		}
		return m.run(m.fetch(m.vm.scriptContext(), target, false))
	}
}

// meta returns import.meta for the module at url.
func (m *moduleMap) meta(url string) *goja.Object {
	rt := m.vm.runtime
	meta := rt.NewObject()
	_ = meta.Set("url", url)
	_ = meta.Set("resolve", func(spec string) string {
		target, err := m.imports.resolve(spec, url, m.base)
		if err != nil {
			panic(rt.NewTypeError(err.Error()))
		}
		return target
	})
	// Used by the code of deferBody.
	_ = meta.DefineDataProperty("fail", rt.ToValue(func(call goja.FunctionCall) goja.Value {
		m.vm.ReportError(errors.New(describeThrown(call.Argument(0))))
		return goja.Undefined()
	}), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE)
	return meta
}

// describeThrown renders a thrown value for the console.
func describeThrown(v goja.Value) string {
	if obj, ok := v.(*goja.Object); ok {
		if stack := obj.Get("stack"); stack != nil && !goja.IsUndefined(stack) {
			return stack.String()
		}
	}
	return v.String()
}
