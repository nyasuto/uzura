package cdp

import (
	"encoding/json"
	"fmt"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
)

func (d *DOMDomain) describeNode(_ *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID        int    `json:"nodeId"`
		BackendNodeID int    `json:"backendNodeId"`
		ObjectID      string `json:"objectId"`
		Depth         *int   `json:"depth"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	// Resolve node from any of the provided identifiers.
	var n dom.Node
	switch {
	case p.NodeID != 0:
		n = d.store.Lookup(p.NodeID)
	case p.BackendNodeID != 0:
		n = d.store.Lookup(p.BackendNodeID)
	case p.ObjectID != "":
		var err error
		if n, err = d.nodeOfObject(p.ObjectID); err != nil {
			return nil, nil, err
		}
	}

	// If we still don't have a node, try to resolve from the document root.
	if n == nil && d.page.Document() != nil {
		n = d.page.Document()
	}

	if n == nil {
		return nil, nil, fmt.Errorf("node not found")
	}

	depth := 0
	if p.Depth != nil {
		depth = *p.Depth
	}

	node := d.serializeNode(n, depth)
	r, err := json.Marshal(map[string]interface{}{"node": node})
	return r, nil, err
}

// nodeOfObject returns the node that a remote object stands for.
func (d *DOMDomain) nodeOfObject(objectID string) (n dom.Node, err error) {
	err = d.page.WithVM(func(vm *js.VM) error {
		v, valueErr := d.objects.Value(vm, objectID)
		if valueErr != nil {
			return valueErr
		}
		if n = vm.NodeOf(v); n == nil {
			return fmt.Errorf("object is not a node: %s", objectID)
		}
		return nil
	})
	return n, err
}

// resolveNode returns the remote object for a node, the reverse of
// describeNode. Clients use the two to move a handle between worlds.
func (d *DOMDomain) resolveNode(_ *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID        int `json:"nodeId"`
		BackendNodeID int `json:"backendNodeId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}
	id := p.NodeID
	if id == 0 {
		id = p.BackendNodeID
	}
	n := d.store.Lookup(id)
	if n == nil {
		return nil, nil, fmt.Errorf("node not found: %d", id)
	}

	var object RemoteObject
	err := d.page.WithVM(func(vm *js.VM) error {
		d.objects.UseVM(vm)
		object = d.objects.SerializeGojaValue(vm.WrapNode(n))
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	r, err := json.Marshal(map[string]interface{}{"object": object})
	return r, nil, err
}
