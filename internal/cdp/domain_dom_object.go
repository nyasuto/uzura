package cdp

import (
	"cmp"
	"encoding/json"
	"fmt"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
)

func (d *DOMDomain) describeNode(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID        int    `json:"nodeId"`
		BackendNodeID int    `json:"backendNodeId"`
		ObjectID      string `json:"objectId"`
		Depth         *int   `json:"depth"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	var n dom.Node
	var err error
	switch {
	case p.ObjectID != "":
		n, err = d.nodeOfObject(vm, p.ObjectID)
	case p.NodeID != 0 || p.BackendNodeID != 0:
		n, err = d.node(vm, cmp.Or(p.NodeID, p.BackendNodeID))
	default:
		n, err = d.document(vm)
	}
	if err != nil {
		return nil, nil, err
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
func (d *DOMDomain) nodeOfObject(vm *js.VM, objectID string) (dom.Node, error) {
	if _, err := d.document(vm); err != nil { // to which the ID of the node will belong
		return nil, err
	}
	v, err := d.objects.Value(vm, objectID)
	if err != nil {
		return nil, err
	}
	n := vm.NodeOf(v)
	if n == nil {
		return nil, fmt.Errorf("object is not a node: %s", objectID)
	}
	return n, nil
}

// resolveNode returns the remote object for a node, the reverse of
// describeNode. Clients use the two to move a handle between worlds.
func (d *DOMDomain) resolveNode(vm *js.VM, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID        int `json:"nodeId"`
		BackendNodeID int `json:"backendNodeId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}
	n, err := d.node(vm, cmp.Or(p.NodeID, p.BackendNodeID))
	if err != nil {
		return nil, nil, err
	}

	object := d.objects.Reference(vm, vm.WrapNode(n))
	r, err := json.Marshal(map[string]interface{}{"object": object})
	return r, nil, err
}
