package cdp

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
)

// DOMDomain handles CDP DOM domain methods.
type DOMDomain struct {
	*pageState
	store *NodeStore
}

func newDOMDomain(s *pageState) *DOMDomain {
	return &DOMDomain{pageState: s, store: NewNodeStore()}
}

// Register adds DOM domain handlers to the registry.
func (d *DOMDomain) Register(r HandlerRegistry) {
	r.HandleSession("DOM.enable", d.enable)
	for method, handler := range map[string]nodeHandler{
		"DOM.getDocument":       d.getDocument,
		"DOM.querySelector":     d.querySelector,
		"DOM.querySelectorAll":  d.querySelectorAll,
		"DOM.getOuterHTML":      d.getOuterHTML,
		"DOM.setOuterHTML":      d.setOuterHTML,
		"DOM.getAttributes":     d.getAttributes,
		"DOM.describeNode":      d.describeNode,
		"DOM.resolveNode":       d.resolveNode,
		"DOM.setAttributeValue": d.setAttributeValue,
		"DOM.removeAttribute":   d.removeAttribute,
		"DOM.requestChildNodes": d.requestChildNodes,
	} {
		r.HandleSession(method, d.exclusive(handler))
	}
}

// nodeHandler processes a method that reads or changes the document. It has
// exclusive use of vm, and with that of the document.
type nodeHandler func(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error)

func (d *DOMDomain) exclusive(h nodeHandler) SessionHandler {
	return func(sess *Session, params json.RawMessage) (result json.RawMessage, events []Event, err error) {
		var p struct {
			ObjectID string `json:"objectId"` // some of the methods have it
		}
		_ = json.Unmarshal(params, &p) // which h does again
		if waitErr := d.awaitObjects(sess.ctx, p.ObjectID); waitErr != nil {
			return nil, nil, waitErr
		}
		err = d.withVM(sess.ctx, func(vm *js.VM) (err error) {
			result, events, err = h(vm, params)
			return err
		})
		return result, events, err
	}
}

// document returns the document of vm. IDs of nodes from earlier ones are
// not valid any more.
func (d *DOMDomain) document(vm *js.VM) (*dom.Document, error) {
	doc := vm.Document()
	if doc == nil {
		return nil, errors.New("no document loaded")
	}
	d.store.UseDocument(doc)
	return doc, nil
}

// node returns the node of the document of vm with the given ID.
func (d *DOMDomain) node(vm *js.VM, id int) (dom.Node, error) {
	if _, err := d.document(vm); err != nil {
		return nil, err
	}
	n := d.store.Lookup(id)
	if n == nil {
		return nil, fmt.Errorf("node not found: %d", id)
	}
	return n, nil
}

func (d *DOMDomain) enable(_ *Session, _ json.RawMessage) (json.RawMessage, []Event, error) {
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

func (d *DOMDomain) getDocument(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	doc, err := d.document(vm)
	if err != nil {
		return nil, nil, err
	}

	var p struct {
		Depth *int `json:"depth"`
	}
	if params != nil {
		_ = json.Unmarshal(params, &p)
	}
	depth := 2 // CDP default
	if p.Depth != nil {
		depth = *p.Depth
	}

	node := d.serializeNode(doc, depth)
	r, err := json.Marshal(map[string]interface{}{"root": node})
	return r, nil, err
}

func (d *DOMDomain) querySelector(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID   int    `json:"nodeId"`
		Selector string `json:"selector"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	var found *dom.Element
	var qerr error
	switch v := n.(type) {
	case *dom.Document:
		found, qerr = v.QuerySelector(p.Selector)
	case *dom.Element:
		found, qerr = v.QuerySelector(p.Selector)
	default:
		return nil, nil, fmt.Errorf("node %d does not support querySelector", p.NodeID)
	}
	if qerr != nil {
		return nil, nil, fmt.Errorf("querySelector: %w", qerr)
	}

	nodeID := 0
	if found != nil {
		nodeID = d.store.Bind(found)
	}
	r, err := json.Marshal(map[string]int{"nodeId": nodeID})
	return r, nil, err
}

func (d *DOMDomain) querySelectorAll(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID   int    `json:"nodeId"`
		Selector string `json:"selector"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	var elems []*dom.Element
	var qerr error
	switch v := n.(type) {
	case *dom.Document:
		elems, qerr = v.QuerySelectorAll(p.Selector)
	case *dom.Element:
		elems, qerr = v.QuerySelectorAll(p.Selector)
	default:
		return nil, nil, fmt.Errorf("node %d does not support querySelectorAll", p.NodeID)
	}
	if qerr != nil {
		return nil, nil, fmt.Errorf("querySelectorAll: %w", qerr)
	}

	ids := make([]int, len(elems))
	for i, e := range elems {
		ids[i] = d.store.Bind(e)
	}
	r, err := json.Marshal(map[string]interface{}{"nodeIds": ids})
	return r, nil, err
}

func (d *DOMDomain) getOuterHTML(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID int `json:"nodeId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	html := dom.OuterHTML(n)
	r, err := json.Marshal(map[string]string{"outerHTML": html})
	return r, nil, err
}

func (d *DOMDomain) setOuterHTML(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID    int    `json:"nodeId"`
		OuterHTML string `json:"outerHTML"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	elem, ok := n.(*dom.Element)
	if !ok {
		return nil, nil, fmt.Errorf("setOuterHTML only supported on elements")
	}

	parent := elem.ParentNode()
	if parent == nil {
		return nil, nil, fmt.Errorf("cannot replace root element")
	}

	if err = elem.SetInnerHTML(p.OuterHTML); err != nil {
		return nil, nil, fmt.Errorf("setOuterHTML: %w", err)
	}
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

func (d *DOMDomain) getAttributes(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID int `json:"nodeId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	elem, ok := n.(*dom.Element)
	if !ok {
		return nil, nil, fmt.Errorf("node %d is not an element", p.NodeID)
	}

	attrs := elem.Attributes()
	flat := make([]string, 0, len(attrs)*2)
	for _, a := range attrs {
		flat = append(flat, a.Key, a.Val)
	}
	r, err := json.Marshal(map[string]interface{}{"attributes": flat})
	return r, nil, err
}

func (d *DOMDomain) setAttributeValue(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID int    `json:"nodeId"`
		Name   string `json:"name"`
		Value  string `json:"value"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	elem, ok := n.(*dom.Element)
	if !ok {
		return nil, nil, fmt.Errorf("node %d is not an element", p.NodeID)
	}

	elem.SetAttribute(p.Name, p.Value)
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

func (d *DOMDomain) removeAttribute(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID int    `json:"nodeId"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	elem, ok := n.(*dom.Element)
	if !ok {
		return nil, nil, fmt.Errorf("node %d is not an element", p.NodeID)
	}

	elem.RemoveAttribute(p.Name)
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

func (d *DOMDomain) requestChildNodes(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID int  `json:"nodeId"`
		Depth  *int `json:"depth"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	n, err := d.node(vm, p.NodeID)
	if err != nil {
		return nil, nil, err
	}

	depth := 1
	if p.Depth != nil {
		depth = *p.Depth
	}

	children := d.serializeChildren(n, depth)
	evtData, _ := json.Marshal(map[string]interface{}{
		"parentId": p.NodeID,
		"nodes":    children,
	})

	events := []Event{
		{Method: "DOM.setChildNodes", Params: evtData},
	}

	r, _ := json.Marshal(struct{}{})
	return r, events, nil
}

// serializeNode converts a DOM node to the CDP Node JSON representation.
func (d *DOMDomain) serializeNode(n dom.Node, depth int) map[string]interface{} {
	nodeID := d.store.Bind(n)
	result := map[string]interface{}{
		"nodeId":        nodeID,
		"backendNodeId": nodeID,
		"nodeType":      int(n.NodeType()),
		"nodeName":      n.NodeName(),
		"localName":     localName(n),
		"nodeValue":     nodeValue(n),
	}

	childCount := countChildren(n)
	result["childNodeCount"] = childCount

	if elem, ok := n.(*dom.Element); ok {
		attrs := elem.Attributes()
		flat := make([]string, 0, len(attrs)*2)
		for _, a := range attrs {
			flat = append(flat, a.Key, a.Val)
		}
		result["attributes"] = flat
	}

	if depth > 0 && childCount > 0 {
		result["children"] = d.serializeChildren(n, depth)
	}

	return result
}

func (d *DOMDomain) serializeChildren(n dom.Node, depth int) []map[string]interface{} {
	var children []map[string]interface{}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		children = append(children, d.serializeNode(c, depth-1))
	}
	return children
}

func localName(n dom.Node) string {
	if elem, ok := n.(*dom.Element); ok {
		return elem.LocalName()
	}
	return ""
}

func nodeValue(n dom.Node) string {
	switch v := n.(type) {
	case *dom.Text:
		return v.Data
	case *dom.Comment:
		return v.Data
	default:
		return ""
	}
}

func countChildren(n dom.Node) int {
	count := 0
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		count++
	}
	return count
}
