package uzura

import (
	"context"

	"github.com/nyasuto/uzura/internal/dom"
)

// Element is an element of a [Page]. Once the page has gone elsewhere or a
// script has removed the element, it can still be read, but acting on it fails
// with [ErrStale].
type Element struct {
	page *Page
	el   *dom.Element
}

// Text returns the visible text of the element, or its hidden text if it has no
// other.
func (e *Element) Text() string { return dom.ElementText(e.el) }

// Attr returns the value of an attribute, and whether the element has it. URLs,
// as in href, are returned as the page has them, which may be relative.
func (e *Element) Attr(name string) (value string, ok bool) {
	return e.el.GetAttribute(name), e.el.HasAttribute(name)
}

// HTML returns the element, including its own tag, as HTML.
func (e *Element) HTML() string { return dom.OuterHTML(e.el) }

// Find returns the first element inside this one that matches a CSS selector.
// The error is [ErrNotFound] if there is none.
func (e *Element) Find(selector string) (*Element, error) { return e.page.first(e.el, selector) }

// FindAll returns all elements inside this one that match a CSS selector. It is
// not an error if there are none.
func (e *Element) FindAll(selector string) ([]*Element, error) { return e.page.all(e.el, selector) }

// Click clicks the element: a link is followed, a checkbox changes, a button
// submits its form. It reports whether the page went to another one.
//
// A form with invalid fields is not submitted, see [ValidationError].
func (e *Element) Click(ctx context.Context) (navigated bool, err error) {
	return e.act(func() (bool, error) { return e.page.page.Click(ctx, e.el) })
}

// Fill enters value into a text field, or selects the option of a <select> that
// has this value. Attr("value") then returns the new value of a field, also of a
// <textarea>, whose Text stays as it was. It reports whether the page went to
// another one, which only a script can cause.
//
// Fields that a user could not change, because they are hidden or readonly, are
// filled in as well: without scripts there may be no other way to set them.
func (e *Element) Fill(ctx context.Context, value string) (navigated bool, err error) {
	return e.act(func() (bool, error) { return e.page.page.Fill(ctx, e.el, value) })
}

// Submit submits the form that the element is or belongs to, like the Enter key.
// It reports whether the page went to another one, which a script can prevent.
//
// A form with invalid fields is not submitted, see [ValidationError].
func (e *Element) Submit(ctx context.Context) (navigated bool, err error) {
	return e.act(func() (bool, error) { return e.page.page.Submit(ctx, e.el) })
}

func (e *Element) act(action func() (navigated bool, err error)) (navigated bool, err error) {
	if !e.page.document().IsConnected(e.el) {
		return false, ErrStale
	}
	return e.page.move(action)
}
