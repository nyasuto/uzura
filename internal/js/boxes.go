package js

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/dom"
)

//go:embed boxes.js
var boxesSource string

var boxesProgram = goja.MustCompile("uzura:boxes.js", boxesSource, true)

// The boxes form a grid that fills the viewport. When it is full, the oldest
// box is given away; its element gets a new one the next time it is asked for.
const (
	viewportWidth, viewportHeight = 1280, 720
	boxWidth, boxHeight           = 40, 20
	boxesPerRow                   = viewportWidth / boxWidth
	boxCount                      = boxesPerRow * (viewportHeight / boxHeight)
)

// boxes assigns places to elements for tools that click by coordinates.
type boxes struct {
	next                      int
	owner                     [boxCount]*dom.Element
	index                     map[*dom.Element]int
	element, label, svg, list *goja.Object // prototypes of the wrappers
}

// WithBoxes gives every visible element a place in the viewport, along with
// the DOM members that automation tools use to look it up. The places are made
// up, because there is no layout, but ElementAt leads back to the element.
func WithBoxes() Option {
	return func(vm *VM) { vm.withBoxes = true }
}

func (b *docBinder) setupBoxes() error {
	rt := b.vm.runtime
	s := &boxes{index: make(map[*dom.Element]int)}

	native := rt.NewObject()
	element := func(v goja.Value) *dom.Element {
		el, _ := b.unwrapNode(v).(*dom.Element)
		return el
	}
	orNull := func(el *dom.Element) goja.Value {
		if el == nil {
			return goja.Null()
		}
		return b.wrapElement(el)
	}
	for name, value := range map[string]interface{}{
		"viewport":  []interface{}{viewportWidth, viewportHeight},
		"localName": func(v goja.Value) string { return element(v).LocalName() },
		"control":   func(v goja.Value) goja.Value { return orNull(b.labeledControl(element(v))) },
		"contains":  func(v, other goja.Value) bool { return b.nodeOf(v).Contains(b.nodeOf(other)) },
		"root":      func(v goja.Value) goja.Value { return b.wrapNode(rootOf(b.nodeOf(v))) },
		"box": func(v goja.Value) goja.Value {
			if x, y, ok := s.place(b.doc, element(v)); ok {
				return rt.NewArray(x, y, boxWidth, boxHeight)
			}
			return goja.Null()
		},
		"elementFromPoint": func(x, y float64) goja.Value { return orNull(s.at(b.doc, x, y)) },
	} {
		if err := native.Set(name, value); err != nil {
			return err
		}
	}

	v, err := rt.RunProgram(boxesProgram)
	if err != nil {
		return err
	}
	setup, ok := goja.AssertFunction(v)
	if !ok {
		return fmt.Errorf("boxes.js is not a function")
	}
	result, err := setup(goja.Undefined(), native)
	if err != nil {
		return err
	}
	protos := result.ToObject(rt)
	for name, proto := range map[string]**goja.Object{
		"element": &s.element, "label": &s.label, "svg": &s.svg, "list": &s.list,
	} {
		*proto = protos.Get(name).ToObject(rt)
	}
	b.boxes = s
	return nil
}

// prototype returns the object that the wrapper of el inherits from.
func (s *boxes) prototype(el *dom.Element) *goja.Object {
	switch {
	case el.LocalName() == "label":
		return s.label
	case closestElement(el, "svg") != nil:
		return s.svg
	}
	return s.element
}

// place returns the position of the box of el, unless el is not visible.
func (s *boxes) place(doc *dom.Document, el *dom.Element) (x, y int, ok bool) {
	if rootOf(el) != dom.Node(doc) || isHidden(el) {
		return 0, 0, false
	}
	i, ok := s.index[el]
	if !ok {
		i = s.next
		s.next = (s.next + 1) % boxCount
		if old := s.owner[i]; old != nil {
			delete(s.index, old)
		}
		s.owner[i], s.index[el] = el, i
	}
	return i % boxesPerRow * boxWidth, i / boxesPerRow * boxHeight, true
}

// at returns the element whose box contains the point, or nil.
func (s *boxes) at(doc *dom.Document, x, y float64) *dom.Element {
	if !(x >= 0 && x < viewportWidth && y >= 0 && y < viewportHeight) {
		return nil
	}
	el := s.owner[int(y)/boxHeight*boxesPerRow+int(x)/boxWidth]
	if el == nil || rootOf(el) != dom.Node(doc) || isHidden(el) {
		return nil
	}
	return el
}

// isHidden reports whether the document itself says that el is not shown.
// Style sheets are not taken into account.
func isHidden(el *dom.Element) bool {
	for n := dom.Node(el); n != nil; n = n.ParentNode() {
		e, ok := n.(*dom.Element)
		if !ok {
			continue
		}
		switch e.LocalName() {
		case "head", "script", "style", "template", "noscript", "datalist":
			return true
		case "input":
			if inputType(e) == "hidden" {
				return true
			}
		}
		style := strings.ToLower(strings.ReplaceAll(e.GetAttribute("style"), " ", ""))
		if e.HasAttribute("hidden") || strings.Contains(style, "display:none") {
			return true
		}
	}
	return false
}

func rootOf(n dom.Node) dom.Node {
	for n.ParentNode() != nil {
		n = n.ParentNode()
	}
	return n
}

// nodeOf is unwrapNode that also accepts the document.
func (b *docBinder) nodeOf(v goja.Value) dom.Node {
	if v.SameAs(b.vm.runtime.Get("document")) {
		return b.doc
	}
	return b.unwrapNode(v)
}

// ElementAt returns the element that has its box at a point of the viewport,
// or nil. It needs WithBoxes.
func (vm *VM) ElementAt(x, y float64) *dom.Element {
	if vm.binder == nil || vm.binder.boxes == nil {
		return nil
	}
	return vm.binder.boxes.at(vm.binder.doc, x, y)
}

// DispatchMouse delivers a mouse event such as mousedown to el.
func (vm *VM) DispatchMouse(ctx context.Context, el *dom.Element, eventType string) error {
	defer vm.beginUserAction()()
	return vm.act(ctx, func(b *docBinder) error {
		b.dispatchEvent(el, b.newEvent(eventType, true, true))
		return nil
	})
}

// WrapNode returns the script object that stands for a node of the document.
func (vm *VM) WrapNode(n dom.Node) goja.Value {
	if vm.binder == nil {
		return goja.Null()
	}
	return vm.binder.wrapNode(n)
}

// NodeOf returns the node that a script object stands for, or nil. Call it
// within Guard: looking at an object can run code of the page.
func (vm *VM) NodeOf(v goja.Value) dom.Node {
	obj, ok := v.(*goja.Object)
	if !ok || vm.binder == nil {
		return nil
	}
	if obj.SameAs(vm.runtime.Get("document")) {
		return vm.binder.doc
	}
	if goNode := obj.Get("_goNode"); goNode != nil {
		n, _ := goNode.Export().(dom.Node)
		return n
	}
	return nil
}
