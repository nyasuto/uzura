package cdp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
)

func (d *DOMDomain) describeNode(sess *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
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
		n, err = d.nodeOfObject(sess.ctx, p.ObjectID)
	case p.NodeID != 0 || p.BackendNodeID != 0:
		n, err = d.node(cmp.Or(p.NodeID, p.BackendNodeID))
	default:
		n, err = d.document()
	}
	if err == nil {
		_, err = d.document() // which the ID will belong to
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
func (d *DOMDomain) nodeOfObject(ctx context.Context, objectID string) (n dom.Node, err error) {
	err = d.withVM(ctx, func(vm *js.VM) error {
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
func (d *DOMDomain) resolveNode(sess *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		NodeID        int `json:"nodeId"`
		BackendNodeID int `json:"backendNodeId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}
	n, err := d.node(cmp.Or(p.NodeID, p.BackendNodeID))
	if err != nil {
		return nil, nil, err
	}

	var object RemoteObject
	err = d.withVM(sess.ctx, func(vm *js.VM) error {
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
