package mcp

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

var errNoDocument = errors.New("error: no document loaded")

// FindElement returns the element of h that selector names: a CSS selector, or
// "node:N" for a NodeID of the last semantic tree of the page. The error tells
// the model what to do about it.
func (ps *PageSession) FindElement(h *heldPage, selector string) (*dom.Element, error) {
	doc := h.Document()
	if doc == nil {
		return nil, errNoDocument
	}
	if id, ok := parseNodeSelector(selector); ok {
		return ps.elementByID(h, id)
	}
	// Not the first one of FindElements: to look for all of them can take
	// forever on a deep page, even if the first one is found at once.
	el, err := doc.QuerySelector(selector)
	if err != nil {
		return nil, fmt.Errorf("selector error: %w", err)
	}
	if el == nil {
		return nil, fmt.Errorf("no element matches selector: %s", selector)
	}
	return el, nil
}

// FindElements returns all elements of h that selector names, in the same ways
// as for FindElement. It is no error if a CSS selector matches nothing.
func (ps *PageSession) FindElements(h *heldPage, selector string) ([]*dom.Element, error) {
	doc := h.Document()
	if doc == nil {
		return nil, errNoDocument
	}
	if id, ok := parseNodeSelector(selector); ok {
		el, err := ps.elementByID(h, id)
		if err != nil {
			return nil, err
		}
		return []*dom.Element{el}, nil
	}
	elements, err := doc.QuerySelectorAll(selector)
	if err != nil {
		return nil, fmt.Errorf("selector error: %w", err)
	}
	return elements, nil
}

// elementByID returns the element that a NodeID of the last semantic tree
// stands for, if it is still on the page.
func (ps *PageSession) elementByID(h *heldPage, id int) (*dom.Element, error) {
	el := ps.GetNodeByID(h, id)
	if el == nil {
		return nil, fmt.Errorf("no element for node ID: %d (run semantic_tree first, on the same page)", id)
	}
	if !isInDocument(el, h.Document()) {
		return nil, fmt.Errorf("the element with node ID %d is no longer on the page (run semantic_tree again)", id)
	}
	return el, nil
}

// isInDocument reports whether el is still a part of doc. A script may have
// replaced it since the semantic tree was built.
func isInDocument(el *dom.Element, doc *dom.Document) bool {
	for n := dom.Node(el); n != nil; n = n.ParentNode() {
		if n == dom.Node(doc) {
			return true
		}
	}
	return false
}

// parseNodeSelector parses a "node:N" selector and returns the NodeID.
// Returns (id, true) if valid, or (0, false) if not a node selector.
func parseNodeSelector(selector string) (int, bool) {
	if !strings.HasPrefix(selector, "node:") {
		return 0, false
	}
	idStr := strings.TrimPrefix(selector, "node:")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}
