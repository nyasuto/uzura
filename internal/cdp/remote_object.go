package cdp

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"sync"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/js"
)

// RemoteObject is the CDP Runtime.RemoteObject structure.
type RemoteObject struct {
	Type      string      `json:"type"`
	Subtype   string      `json:"subtype,omitempty"`
	ClassName string      `json:"className,omitempty"`
	Value     interface{} `json:"value,omitempty"`
	// Unserializable is a value that JSON cannot express, as JavaScript.
	Unserializable string `json:"unserializableValue,omitempty"`
	Description    string `json:"description,omitempty"`
	ObjectID       string `json:"objectId,omitempty"`
}

// ObjectStore manages remote object references for a CDP session.
type ObjectStore struct {
	mu     sync.Mutex
	nextID int
	byID   map[string]interface{}
	vm     *js.VM // owner of the goja values in byID
}

// NewObjectStore creates an empty ObjectStore.
func NewObjectStore() *ObjectStore {
	return &ObjectStore{
		nextID: 1,
		byID:   make(map[string]interface{}),
	}
}

// Store saves a value and returns its objectId.
func (s *ObjectStore) Store(v interface{}) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := fmt.Sprintf("obj-%d", s.nextID)
	s.nextID++
	s.byID[id] = v
	return id
}

// Get retrieves a stored value by objectId.
func (s *ObjectStore) Get(id string) (interface{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byID[id]
	return v, ok
}

// Release forgets the value with the given objectId.
func (s *ObjectStore) Release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
}

// UseVM must be called before values of vm are stored or read. Values of the
// previous VM are dropped, because they cannot be used in another one.
func (s *ObjectStore) UseVM(vm *js.VM) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vm == vm {
		return
	}
	s.vm = vm
	for id, v := range s.byID {
		if _, ok := v.(goja.Value); ok {
			delete(s.byID, id)
		}
	}
}

// Value returns the stored value with the given objectId for use in vm.
func (s *ObjectStore) Value(vm *js.VM, id string) (goja.Value, error) {
	s.UseVM(vm)
	stored, ok := s.Get(id)
	if !ok {
		return nil, fmt.Errorf("object not found: %s", id)
	}
	if v, ok := stored.(goja.Value); ok {
		return v, nil
	}
	return vm.Runtime().ToValue(stored), nil
}

// serializePrimitive converts a value that is copied to the client in any case.
func serializePrimitive(v interface{}) (ro RemoteObject, ok bool) {
	switch val := v.(type) {
	case bool:
		return RemoteObject{Type: "boolean", Value: val}, true
	case string:
		return RemoteObject{Type: "string", Value: val}, true
	case int:
		return serializePrimitive(int64(val))
	case int64:
		return RemoteObject{Type: "number", Value: val, Description: strconv.FormatInt(val, 10)}, true
	case float64:
		name := ""
		switch {
		case math.IsNaN(val):
			name = "NaN"
		case math.IsInf(val, 1):
			name = "Infinity"
		case math.IsInf(val, -1):
			name = "-Infinity"
		case val == 0 && math.Signbit(val):
			name = "-0"
		default:
			return RemoteObject{Type: "number", Value: val, Description: fmt.Sprintf("%v", val)}, true
		}
		return RemoteObject{Type: "number", Unserializable: name, Description: name}, true
	case *big.Int:
		text := val.String() + "n"
		return RemoteObject{Type: "bigint", Unserializable: text, Description: text}, true
	}
	return RemoteObject{}, false
}

// SerializeValue converts a Go value to a CDP RemoteObject.
// For complex types (objects, arrays), it stores them and assigns objectIds.
func (s *ObjectStore) SerializeValue(v interface{}) RemoteObject {
	if v == nil {
		return RemoteObject{Type: "undefined"}
	}
	if ro, ok := serializePrimitive(v); ok {
		return ro
	}
	ro := RemoteObject{Type: "object", ClassName: "Object", ObjectID: s.Store(v)}
	switch val := v.(type) {
	case []interface{}:
		ro.Subtype, ro.ClassName, ro.Description = "array", "Array", fmt.Sprintf("Array(%d)", len(val))
	case map[string]interface{}:
		ro.Description = "Object"
	default: // such as DOM proxy objects
		ro.Description = fmt.Sprintf("%v", val)
	}
	return ro
}

// SerializeGojaValue converts a raw goja.Value to a CDP RemoteObject.
// It stores the original goja.Value (not exported) so callFunctionOn can use it.
func (s *ObjectStore) SerializeGojaValue(v goja.Value) RemoteObject {
	if v == nil || goja.IsUndefined(v) {
		return RemoteObject{Type: "undefined"}
	}
	if goja.IsNull(v) {
		return RemoteObject{Type: "object", Subtype: "null", Value: json.RawMessage("null")}
	}
	obj, ok := v.(*goja.Object)
	if !ok {
		// Objects are not exported: that would copy them with everything
		// they refer to, and run their getters.
		if ro, primitive := serializePrimitive(v.Export()); primitive {
			return ro
		}
		return RemoteObject{Type: "symbol", Description: v.String(), ObjectID: s.Store(v)}
	}

	ro := RemoteObject{Type: "object", ClassName: obj.ClassName(), Description: obj.ClassName(), ObjectID: s.Store(v)}
	switch {
	case property(obj, "nodeType") != "":
		ro.Subtype, ro.ClassName, ro.Description = "node", "Node", property(obj, "nodeName")
	case ro.ClassName == "Array":
		ro.Subtype, ro.Description = "array", "Array("+property(obj, "length")+")"
	}
	return ro
}

// property returns a property as text, or "" if there is none or its getter
// throws, which must not keep the client from getting hold of the object.
func property(obj *goja.Object, name string) (text string) {
	defer func() {
		if r := recover(); r != nil {
			if _, thrown := r.(*goja.Exception); !thrown {
				panic(r) // such as an interrupt
			}
			text = ""
		}
	}()
	if v := obj.Get(name); v != nil && !goja.IsUndefined(v) {
		return v.String()
	}
	return ""
}

// SerializeByValue converts a goja.Value to a RemoteObject that carries a copy
// of the value, the way JSON.stringify writes it, instead of an objectId.
func (s *ObjectStore) SerializeByValue(v goja.Value) (RemoteObject, error) {
	ro := s.SerializeGojaValue(v)
	obj, ok := v.(*goja.Object)
	if !ok || ro.ObjectID == "" {
		return ro, nil
	}
	s.Release(ro.ObjectID)
	ro.ObjectID = ""
	if ro.Subtype == "node" {
		ro.Value = struct{}{}
		return ro, nil
	}
	data, err := obj.MarshalJSON()
	if err != nil {
		return ro, fmt.Errorf("object cannot be returned by value: %w", err)
	}
	ro.Value = json.RawMessage(data)
	return ro, nil
}

// SerializeForConsole converts a list of Go values to RemoteObjects for console events.
func (s *ObjectStore) SerializeForConsole(args []interface{}) []RemoteObject {
	result := make([]RemoteObject, len(args))
	for i, arg := range args {
		result[i] = s.SerializeValue(arg)
	}
	return result
}
