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

// ObjectStore keeps the script values that a client holds references to.
type ObjectStore struct {
	mu     sync.Mutex
	nextID int
	newest *js.VM // of the values in byID
	byID   map[string]remoteValue
}

// remoteValue is a script value. It must not get into any other VM.
type remoteValue struct {
	vm    *js.VM
	value goja.Value
}

// NewObjectStore creates an empty ObjectStore.
func NewObjectStore() *ObjectStore {
	return &ObjectStore{byID: make(map[string]remoteValue)}
}

func (s *ObjectStore) store(vm *js.VM, v goja.Value) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if vm != s.newest {
		s.newest = vm
		for id, stored := range s.byID {
			if stored.vm.Ended() {
				delete(s.byID, id)
			}
		}
	}
	s.nextID++
	id := fmt.Sprintf("obj-%d", s.nextID)
	s.byID[id] = remoteValue{vm, v}
	return id
}

// Release forgets the value with the given objectId.
func (s *ObjectStore) Release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
}

// owner returns the VM that the value with the given objectId belongs to.
func (s *ObjectStore) owner(id string) *js.VM {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byID[id].vm
}

// Value returns the value of vm with the given objectId.
func (s *ObjectStore) Value(vm *js.VM, id string) (goja.Value, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, ok := s.byID[id]
	if !ok || stored.vm != vm {
		return nil, fmt.Errorf("object not found: %s", id)
	}
	return stored.value, nil
}

// serializePrimitive converts a value that is copied to the client in any case.
func serializePrimitive(v interface{}) RemoteObject {
	switch val := v.(type) {
	case bool:
		return RemoteObject{Type: "boolean", Value: val}
	case string:
		return RemoteObject{Type: "string", Value: val}
	case int:
		return serializePrimitive(int64(val))
	case int64:
		return RemoteObject{Type: "number", Value: val, Description: strconv.FormatInt(val, 10)}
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
			return RemoteObject{Type: "number", Value: val, Description: fmt.Sprintf("%v", val)}
		}
		return RemoteObject{Type: "number", Unserializable: name, Description: name}
	case *big.Int:
		text := val.String() + "n"
		return RemoteObject{Type: "bigint", Unserializable: text, Description: text}
	}
	return RemoteObject{Type: "undefined"}
}

// Reference converts a value of vm to a RemoteObject. Objects stay in the store,
// where the client can refer to them.
func (s *ObjectStore) Reference(vm *js.VM, v goja.Value) RemoteObject {
	ro, stored := describeValue(vm, v)
	if stored {
		ro.ObjectID = s.store(vm, v)
	}
	return ro
}

// Copy converts a value of vm to a RemoteObject that carries the value itself,
// the way JSON.stringify writes it. Call it within a guard of vm, because this
// can run code of the page.
func (s *ObjectStore) Copy(vm *js.VM, v goja.Value) (RemoteObject, error) {
	ro, isObject := describeValue(vm, v)
	if !isObject {
		return ro, nil
	}
	text, err := vm.ToJSON(v)
	if err != nil {
		return ro, fmt.Errorf("object cannot be returned by value: %w", err)
	}
	if text != "" {
		ro.Value = json.RawMessage(text)
	}
	return ro, nil
}

// describeValue converts what can be said about v without running code of the page.
// needsStore reports whether that leaves the value itself out.
func describeValue(vm *js.VM, v goja.Value) (ro RemoteObject, needsStore bool) {
	if v == nil || goja.IsUndefined(v) {
		return RemoteObject{Type: "undefined"}, false
	}
	if goja.IsNull(v) {
		return RemoteObject{Type: "object", Subtype: "null", Value: json.RawMessage("null")}, false
	}
	if _, ok := v.(*goja.Symbol); ok {
		return RemoteObject{Type: "symbol", Description: vm.Describe(v)}, true
	}
	obj, ok := v.(*goja.Object)
	if !ok {
		return serializePrimitive(v.Export()), false
	}

	class := vm.ClassOf(obj)
	ro = RemoteObject{Type: "object", ClassName: class, Description: class}
	if n := vm.NodeOf(v); n != nil {
		ro.Subtype, ro.ClassName, ro.Description = "node", "Node", n.NodeName()
	} else if class == "Array" {
		ro.Subtype, ro.Description = "array", fmt.Sprintf("Array(%s)", obj.Get("length")) // never a getter
	}
	return ro, true
}
