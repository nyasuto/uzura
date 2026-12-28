package js

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

const (
	encURL       = "application/x-www-form-urlencoded"
	encMultipart = "multipart/form-data"
	encPlain     = "text/plain"
)

type formEntry struct {
	name, value string
	file        bool
}

// formOwner returns the form that el belongs to, or nil.
func (b *docBinder) formOwner(el *dom.Element) *dom.Element {
	if el.HasAttribute("form") {
		owner := b.doc.GetElementById(el.GetAttribute("form"))
		if owner != nil && owner.LocalName() == "form" {
			return owner
		}
		return nil
	}
	return closestElement(el, "form")
}

// formControls lists the controls of a form in document order.
func (b *docBinder) formControls(form *dom.Element) []*dom.Element {
	var result []*dom.Element
	walkElements(b.doc, func(el *dom.Element) {
		switch el.LocalName() {
		case "input", "button", "select", "textarea":
			if b.formOwner(el) == form {
				result = append(result, el)
			}
		}
	})
	return result
}

// formEntries collects what a form sends, following the HTML rules for
// successful controls. submitter is the button used, or nil.
func (b *docBinder) formEntries(form, submitter *dom.Element) []formEntry {
	var entries []formEntry
	for _, el := range b.formControls(form) {
		name, kind := el.GetAttribute("name"), inputType(el)
		if isDisabled(el) {
			continue
		}
		if el.LocalName() == "input" && kind == "image" {
			if el == submitter {
				prefix := ""
				if name != "" {
					prefix = name + "."
				}
				entries = append(entries, formEntry{name: prefix + "x", value: "0"}, formEntry{name: prefix + "y", value: "0"})
			}
			continue
		}
		if name == "" {
			continue
		}
		switch el.LocalName() {
		case "button":
			if el != submitter {
				continue
			}
		case "select":
			for _, opt := range dom.SelectedOptions(el) {
				if !opt.HasAttribute("disabled") {
					entries = append(entries, formEntry{name: name, value: controlValue(opt)})
				}
			}
			continue
		case "input":
			switch kind {
			case "submit":
				if el != submitter {
					continue
				}
			case "button", "reset":
				continue
			case "checkbox", "radio":
				if !el.HasAttribute("checked") {
					continue
				}
			case "file":
				entries = append(entries, formEntry{name: name, file: true})
				continue
			}
		}
		entries = append(entries, formEntry{name: name, value: controlValue(el)})
	}
	return entries
}

// formSetting reads a form attribute that the submitter may override.
func formSetting(form, submitter *dom.Element, attr string) string {
	if submitter != nil && submitter.HasAttribute("form"+attr) {
		return submitter.GetAttribute("form" + attr)
	}
	return form.GetAttribute(attr)
}

func formMethod(form, submitter *dom.Element) string {
	switch m := strings.ToLower(formSetting(form, submitter, "method")); m {
	case "post", "dialog":
		return m
	default:
		return "get"
	}
}

// requestSubmit submits a form the way a user does: the fields must be valid,
// then the page's submit listeners run and may cancel it.
func (b *docBinder) requestSubmit(form, submitter *dom.Element) {
	if !b.validateForm(form, submitter) {
		return
	}
	ev := b.newEvent("submit", true, true)
	if submitter != nil {
		_ = ev.Set("submitter", b.wrapElement(submitter))
	}
	if b.dispatchEvent(form, ev) {
		b.submit(form, submitter)
	}
}

// submit builds the request for a form and records it as the next navigation.
func (b *docBinder) submit(form, submitter *dom.Element) {
	method := formMethod(form, submitter)
	if method == "dialog" || !b.doc.Contains(form) {
		return
	}

	action := formSetting(form, submitter, "action")
	target := b.vm.currentURL()
	if strings.TrimSpace(action) != "" {
		resolved, err := b.vm.ResolveURL(action)
		if err != nil {
			b.vm.ReportError(fmt.Errorf("form action: %w", err))
			return
		}
		target = resolved
	}
	target.Fragment = ""

	entries := b.formEntries(form, submitter)
	if method == "get" {
		target.RawQuery = encodeURLEntries(entries)
		b.vm.requestNavigation(&Navigation{Method: http.MethodGet, URL: target.String()})
		return
	}

	body, contentType := encodeBody(entries, strings.ToLower(formSetting(form, submitter, "enctype")))
	b.vm.requestNavigation(&Navigation{
		Method:      http.MethodPost,
		URL:         target.String(),
		Body:        body,
		ContentType: contentType,
	})
}

func encodeBody(entries []formEntry, enctype string) (body []byte, contentType string) {
	var buf bytes.Buffer
	switch enctype {
	case encMultipart:
		w := multipart.NewWriter(&buf)
		for _, e := range entries {
			// Writes to a bytes.Buffer cannot fail.
			if e.file {
				_, _ = w.CreateFormFile(e.name, "")
			} else {
				_ = w.WriteField(e.name, crlf(e.value))
			}
		}
		_ = w.Close()
		return buf.Bytes(), w.FormDataContentType()
	case encPlain:
		for _, e := range entries {
			fmt.Fprintf(&buf, "%s=%s\r\n", e.name, crlf(e.value))
		}
		return buf.Bytes(), encPlain
	default:
		return []byte(encodeURLEntries(entries)), encURL
	}
}

// encodeURLEntries is url.Values.Encode without the sorting: servers may rely
// on the order of the fields.
func encodeURLEntries(entries []formEntry) string {
	pairs := make([]string, 0, len(entries))
	for _, e := range entries {
		pairs = append(pairs, url.QueryEscape(crlf(e.name))+"="+url.QueryEscape(crlf(e.value)))
	}
	return strings.Join(pairs, "&")
}

// crlf normalizes line breaks to CRLF, as form submission requires.
func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}
