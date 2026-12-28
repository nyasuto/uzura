package uzura

import (
	"errors"
	"strings"

	uzerr "github.com/nyasuto/uzura/internal/errors"
	"github.com/nyasuto/uzura/internal/js"
)

// Errors to test for with [errors.Is].
var (
	// ErrNotFound means that no element matches the selector.
	ErrNotFound = errors.New("no such element")
	// ErrInvalidSelector means that the CSS selector cannot be parsed.
	ErrInvalidSelector = uzerr.ErrInvalidSelector
	// ErrStale means that the element is no longer on the page.
	ErrStale = errors.New("the element is no longer on the page")
	// ErrDisabled means that the element, or the button of its form, is disabled.
	ErrDisabled = js.ErrDisabled
	// ErrNotFillable means that the element to fill in is not a text field or a
	// <select>. A checkbox or a radio button is to be clicked instead.
	ErrNotFillable = js.ErrNotFillable
	// ErrNoForm means that the element to submit does not belong to a form.
	ErrNoForm = js.ErrNoForm
	// ErrNoOption means that a <select> has no option with the value.
	ErrNoOption = js.ErrNoOption

	// ErrRobotsDisallowed means that robots.txt disallows the request, see
	// [WithRobots].
	ErrRobotsDisallowed = uzerr.ErrRobotsDisallowed
	// ErrPrivateAddress means that the request would have reached the local
	// network, see [WithPublicOnly].
	ErrPrivateAddress = uzerr.ErrPrivateAddress
	// ErrTooManyRedirects means that a request was redirected more than 10 times.
	ErrTooManyRedirects = uzerr.ErrTooManyRedirects
	// ErrBodyTooLarge means that a page has more than 20 MB, uncompressed.
	ErrBodyTooLarge = uzerr.ErrBodyTooLarge
)

// ValidationError is the error, to get with [errors.As], for a form that was not
// submitted because its fields do not meet the conditions of the page, such as
// required or pattern.
type ValidationError struct {
	Fields []InvalidField
}

// InvalidField says what is wrong with a field.
type InvalidField struct {
	Selector string // a CSS selector for the field, such as input[name="email"]
	Message  string
}

// Error implements the error interface.
func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Selector + ": " + f.Message
	}
	return "form not submitted, invalid fields: " + strings.Join(parts, "; ")
}

// publicError replaces the types of internal errors that callers may look into.
func publicError(err error) error {
	var invalid *js.ValidationError
	if !errors.As(err, &invalid) {
		return err
	}
	public := &ValidationError{Fields: make([]InvalidField, len(invalid.Fields))}
	for i, f := range invalid.Fields {
		public.Fields[i] = InvalidField{Selector: f.Selector, Message: f.Message}
	}
	return public
}
