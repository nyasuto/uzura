package js

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/dop251/goja"
)

// Navigation is a page load requested by a link, a form or a script.
type Navigation struct {
	Method      string
	URL         string
	Body        []byte
	ContentType string
}

// SetURL sets the URL of the bound document, used to resolve relative URLs.
func (vm *VM) SetURL(raw string) {
	vm.pageURL = nil
	if u, err := url.Parse(raw); err == nil {
		vm.pageURL = u
	}
}

// URL returns the URL of the bound document, or "about:blank".
func (vm *VM) URL() string { return vm.currentURL().String() }

// TakeNavigation returns the navigation the page asked for, if any, and
// forgets it.
func (vm *VM) TakeNavigation() *Navigation {
	nav := vm.pendingNav
	vm.pendingNav = nil
	return nav
}

// ResolveURL resolves a URL found in the page. Only http and https are
// supported.
func (vm *VM) ResolveURL(raw string) (*url.URL, error) {
	ref, err := parseReference(raw)
	if err != nil {
		return nil, err
	}
	u := vm.baseURL().ResolveReference(ref)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("unsupported URL %q", raw)
	}
	return u, nil
}

// baseURL returns what relative URLs in the page are relative to.
func (vm *VM) baseURL() *url.URL {
	base := vm.currentURL()
	if vm.binder != nil {
		for _, el := range vm.binder.doc.GetElementsByTagName("base") {
			if el.HasAttribute("href") {
				if ref, err := parseReference(el.GetAttribute("href")); err == nil {
					base = base.ResolveReference(ref)
				}
				break
			}
		}
	}
	return base
}

func parseReference(raw string) (*url.URL, error) {
	raw = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(strings.TrimSpace(raw))
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	u.RawQuery = escapeQuery(u.RawQuery)
	return u, nil
}

// escapeQuery percent-encodes what may not appear in a request line, such as
// spaces and non-ASCII text. net/url leaves the query as it was written.
func escapeQuery(q string) string {
	var sb strings.Builder
	for i := 0; i < len(q); i++ {
		if c := q[i]; c <= ' ' || c >= 0x7f || strings.IndexByte(`"<>'`, c) >= 0 {
			fmt.Fprintf(&sb, "%%%02X", c)
		} else {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// currentURL returns a copy of the document URL.
func (vm *VM) currentURL() *url.URL {
	if vm.pageURL == nil {
		return &url.URL{Scheme: "about", Opaque: "blank"}
	}
	u := *vm.pageURL
	return &u
}

// requestNavigation records nav; the last request wins, as in a browser.
// Moving to a fragment of the current document loads nothing.
func (vm *VM) requestNavigation(nav *Navigation) {
	target, err := url.Parse(nav.URL)
	if err != nil {
		vm.ReportError(err)
		return
	}
	if nav.Method == http.MethodGet && strings.Contains(nav.URL, "#") && sameDocument(target, vm.currentURL()) {
		if vm.binder != nil {
			vm.binder.moveToFragment(target)
		}
		return
	}
	vm.pendingNav = nav
}

func sameDocument(a, b *url.URL) bool {
	x, y := *a, *b
	x.Fragment, x.RawFragment, y.Fragment, y.RawFragment = "", "", "", ""
	return x.String() == y.String()
}

// setupLocation defines location on the window and the document.
func (b *docBinder) setupLocation(document *goja.Object) {
	rt := b.vm.runtime
	loc := rt.NewObject()

	assign := func(call goja.FunctionCall) goja.Value {
		u, err := b.vm.ResolveURL(call.Argument(0).String())
		if err != nil {
			panic(rt.NewTypeError("location: %s", err.Error()))
		}
		b.vm.requestNavigation(&Navigation{Method: http.MethodGet, URL: u.String()})
		return goja.Undefined()
	}
	getter := func(get func(u *url.URL) string) goja.Value {
		return rt.ToValue(func(goja.FunctionCall) goja.Value { return rt.ToValue(get(b.vm.currentURL())) })
	}
	withPrefix := func(prefix, s string) string {
		if s == "" {
			return ""
		}
		return prefix + s
	}

	href := getter((*url.URL).String)
	_ = loc.DefineAccessorProperty("href", href, rt.ToValue(assign), goja.FLAG_FALSE, goja.FLAG_TRUE)
	for name, get := range map[string]func(u *url.URL) string{
		"protocol": func(u *url.URL) string { return u.Scheme + ":" },
		"host":     func(u *url.URL) string { return u.Host },
		"hostname": func(u *url.URL) string { return u.Hostname() },
		"port":     func(u *url.URL) string { return u.Port() },
		"origin":   Origin,
		"search":   func(u *url.URL) string { return withPrefix("?", u.RawQuery) },
		"pathname": func(u *url.URL) string {
			if p := u.EscapedPath(); p != "" {
				return p
			}
			return "/"
		},
	} {
		_ = loc.DefineAccessorProperty(name, getter(get), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	}
	setHash := func(call goja.FunctionCall) goja.Value {
		if u, err := parseReference("#" + strings.TrimPrefix(call.Argument(0).String(), "#")); err == nil {
			target := b.vm.currentURL()
			target.Fragment, target.RawFragment = u.Fragment, u.RawFragment
			b.moveToFragment(target)
		}
		return goja.Undefined()
	}
	hash := getter(func(u *url.URL) string { return withPrefix("#", u.EscapedFragment()) })
	_ = loc.DefineAccessorProperty("hash", hash, rt.ToValue(setHash), goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = loc.Set("assign", assign)
	_ = loc.Set("replace", assign)
	_ = loc.Set("reload", func(goja.FunctionCall) goja.Value {
		b.reload()
		return goja.Undefined()
	})
	_ = loc.Set("toString", func(goja.FunctionCall) goja.Value { return rt.ToValue(b.vm.URL()) })

	get := rt.ToValue(func(goja.FunctionCall) goja.Value { return loc })
	for _, obj := range []*goja.Object{rt.GlobalObject(), document} {
		_ = obj.DefineAccessorProperty("location", get, rt.ToValue(assign), goja.FLAG_TRUE, goja.FLAG_TRUE)
	}
	_ = document.DefineAccessorProperty("URL", href, nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
}

func (b *docBinder) reload() {
	b.vm.pendingNav = &Navigation{Method: http.MethodGet, URL: b.vm.URL()}
}

// Origin returns the origin of a URL, or "null" if it has none.
func Origin(u *url.URL) string {
	if u.Host == "" {
		return "null"
	}
	return u.Scheme + "://" + u.Host
}
