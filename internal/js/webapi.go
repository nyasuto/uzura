package js

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
	"golang.org/x/net/html/charset"
)

// The files in webapi define the network classes of a browser on top of the
// functions of webAPINatives, which they know as native. They share one scope
// and are joined in the order of webAPIFiles.
//
//go:embed webapi/*.js
var webAPISource embed.FS

var webAPIFiles = []string{"events.js", "headers.js", "params.js", "fetch.js", "xhr.js", "observer.js"}

var webAPIProgram = sync.OnceValues(func() (*goja.Program, error) {
	var src strings.Builder
	src.WriteString("(function (native) {\n")
	for _, name := range webAPIFiles {
		part, err := webAPISource.ReadFile("webapi/" + name)
		if err != nil {
			return nil, err
		}
		src.Write(part)
	}
	src.WriteString("return { " + strings.Join(webAPINames, ", ") + " };\n})")
	return goja.Compile("uzura:webapi", src.String(), true)
})

// webAPINames are the globals that the files in webapi define.
var webAPINames = []string{
	"fetch", "Headers", "Request", "Response", "FormData", "XMLHttpRequest",
	"AbortController", "AbortSignal", "DOMException", "URL", "URLSearchParams",
	"IntersectionObserver",
}

// setupWebAPI makes the globals of webAPINames available. Most pages use none of
// them, so the script runs only when the first one is touched.
func (vm *VM) setupWebAPI() {
	rt := vm.runtime
	global := rt.GlobalObject()
	install := sync.OnceFunc(func() {
		prog, err := webAPIProgram()
		if err != nil {
			panic(rt.NewGoError(err))
		}
		factory, err := rt.RunProgram(prog)
		if err != nil {
			panic(err)
		}
		run, _ := goja.AssertFunction(factory)
		exports, err := run(goja.Undefined(), vm.webAPINatives())
		if err != nil {
			panic(err)
		}
		for _, name := range webAPINames {
			_ = global.DefineDataProperty(name, exports.ToObject(rt).Get(name), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE)
		}
	})
	for _, name := range webAPINames {
		_ = global.DefineAccessorProperty(name,
			rt.ToValue(func(goja.FunctionCall) goja.Value {
				install()
				return global.Get(name)
			}),
			rt.ToValue(func(call goja.FunctionCall) goja.Value {
				install()
				_ = global.Set(name, call.Argument(0))
				return goja.Undefined()
			}),
			goja.FLAG_TRUE, goja.FLAG_FALSE)
	}
}

// webAPINatives returns the functions that the files in webapi need from Go.
func (vm *VM) webAPINatives() *goja.Object {
	rt := vm.runtime
	n := rt.NewObject()
	_ = n.Set("send", vm.nativeSend)
	_ = n.Set("resolve", func(raw string) string {
		u, err := vm.ResolveURL(raw)
		if err != nil {
			panic(rt.NewTypeError(err.Error()))
		}
		return u.String()
	})
	_ = n.Set("parseURL", vm.nativeParseURL)
	_ = n.Set("isForbiddenHeader", isForbiddenHeader)
	_ = n.Set("encode", func(s string) goja.Value { return rt.ToValue(rt.NewArrayBuffer([]byte(s))) })
	_ = n.Set("decode", func(call goja.FunctionCall) goja.Value {
		return rt.ToValue(decodeText(exportBytes(call.Argument(0)), call.Argument(1).String()))
	})
	_ = n.Set("escapeQuery", url.QueryEscape)
	_ = n.Set("unescapeQuery", func(s string) string {
		if out, err := url.QueryUnescape(s); err == nil {
			return out
		}
		return s
	})
	_ = n.Set("encodeMultipart", func(pairs [][]string) goja.Value {
		entries := make([]formEntry, 0, len(pairs))
		for _, p := range pairs {
			entries = append(entries, formEntry{name: p[0], value: p[1]})
		}
		body, contentType := encodeBody(entries, encMultipart)
		return rt.NewArray(rt.NewArrayBuffer(body), contentType)
	})
	_ = n.Set("formEntries", func(call goja.FunctionCall) goja.Value {
		form, submitter := vm.elementArg(call.Argument(0)), vm.elementArg(call.Argument(1))
		if form == nil || form.LocalName() != "form" {
			panic(rt.NewTypeError("FormData: the argument is not a form"))
		}
		pairs := []interface{}{}
		for _, e := range vm.binder.formEntries(form, submitter) {
			pairs = append(pairs, []interface{}{e.name, e.value})
		}
		return rt.ToValue(pairs)
	})
	_ = n.Set("post", func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			vm.loop.post(func() { vm.call(fn, goja.Undefined()) })
		}
		return goja.Undefined()
	})
	_ = n.Set("reportError", func(call goja.FunctionCall) goja.Value {
		vm.ReportError(fmt.Errorf("%s", call.Argument(0).String()))
		return goja.Undefined()
	})
	return n
}

// nativeSend is send(method, url, headerPairs, body, credentials, done). It
// returns a function that cancels the request.
func (vm *VM) nativeSend(call goja.FunctionCall) goja.Value {
	rt := vm.runtime
	req := &HTTPRequest{
		Method:      call.Argument(0).String(),
		URL:         call.Argument(1).String(),
		Headers:     make(http.Header),
		Body:        exportBytes(call.Argument(3)),
		Credentials: Credentials(call.Argument(4).String()),
	}
	var pairs [][]string
	if err := rt.ExportTo(call.Argument(2), &pairs); err != nil {
		panic(rt.NewTypeError(err.Error()))
	}
	for _, p := range pairs {
		req.Headers.Set(p[0], p[1])
	}
	done, _ := goja.AssertFunction(call.Argument(5))
	cancel := vm.send(req, func(resp *HTTPResponse, err error) {
		if err != nil {
			vm.call(done, goja.Undefined(), rt.ToValue(err.Error()))
			return
		}
		headers := []interface{}{}
		for name, values := range resp.Headers {
			// Scripts may not see cookies that are set by a response.
			if name != "Set-Cookie" {
				headers = append(headers, []interface{}{name, strings.Join(values, ", ")})
			}
		}
		out := rt.NewObject()
		_ = out.Set("status", resp.Status)
		_ = out.Set("statusText", resp.StatusText)
		_ = out.Set("url", resp.URL)
		_ = out.Set("redirected", resp.Redirected)
		_ = out.Set("headers", headers)
		_ = out.Set("body", rt.NewArrayBuffer(resp.Body))
		vm.call(done, goja.Undefined(), goja.Null(), out)
	})
	return rt.ToValue(func(goja.FunctionCall) goja.Value {
		cancel()
		return goja.Undefined()
	})
}

// nativeParseURL splits a URL into its parts, or returns null.
func (vm *VM) nativeParseURL(call goja.FunctionCall) goja.Value {
	u, err := parseReference(call.Argument(0).String())
	if err != nil {
		return goja.Null()
	}
	if base := call.Argument(1); !goja.IsUndefined(base) {
		b, err := parseReference(base.String())
		if err != nil || !b.IsAbs() {
			return goja.Null()
		}
		u = b.ResolveReference(u)
	}
	if !u.IsAbs() || (u.Host == "" && u.Opaque == "" && u.Scheme != "file") {
		return goja.Null()
	}
	password, _ := u.User.Password()
	parts := map[string]interface{}{
		"protocol": u.Scheme + ":", "username": u.User.Username(), "password": password,
		"hostname": strings.ToLower(u.Hostname()), "port": u.Port(),
		"pathname": u.EscapedPath(), "search": "", "hash": "", "opaque": false, "origin": "null",
	}
	if strings.Contains(u.Hostname(), ":") {
		parts["hostname"] = "[" + strings.ToLower(u.Hostname()) + "]"
	}
	if u.Opaque != "" {
		parts["pathname"], parts["opaque"] = u.Opaque, true
	} else if parts["pathname"] == "" {
		parts["pathname"] = "/"
	}
	if (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		parts["port"] = ""
	}
	if u.RawQuery != "" {
		parts["search"] = "?" + u.RawQuery
	}
	if u.Fragment != "" {
		parts["hash"] = "#" + u.EscapedFragment()
	}
	return vm.runtime.ToValue(parts)
}

// elementArg returns the element behind an optional argument, or nil.
func (vm *VM) elementArg(v goja.Value) *dom.Element {
	if vm.binder == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil
	}
	el, _ := vm.binder.unwrapNode(v).(*dom.Element)
	return el
}

// exportBytes copies an ArrayBuffer or a view on one.
func exportBytes(v goja.Value) []byte {
	if goja.IsUndefined(v) || goja.IsNull(v) {
		return nil
	}
	switch b := v.Export().(type) {
	case goja.ArrayBuffer:
		return bytes.Clone(b.Bytes())
	case []byte:
		return bytes.Clone(b)
	}
	return nil
}

// decodeText converts a response body to text. contentType may name the
// character encoding; UTF-8 is the default.
func decodeText(body []byte, contentType string) string {
	_, params, _ := strings.Cut(strings.ToLower(contentType), "charset=")
	label, _, _ := strings.Cut(params, ";")
	if enc, _ := charset.Lookup(strings.Trim(strings.TrimSpace(label), `"'`)); enc != nil {
		if out, err := io.ReadAll(enc.NewDecoder().Reader(bytes.NewReader(body))); err == nil {
			body = out
		}
	}
	return strings.ToValidUTF8(strings.TrimPrefix(string(body), "\ufeff"), "\ufffd")
}
