package semantic

import (
	"errors"
	"strconv"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

var (
	// ErrUnknownNode is returned for a NodeID that the snapshot does not have.
	ErrUnknownNode = errors.New("unknown node ID")
	// ErrNodeGone is returned if the element of a NodeID was taken off the page.
	ErrNodeGone = errors.New("the element is no longer on the page")
)

// Snapshot is the compressed semantic tree of a document and what its NodeIDs
// stand for. They are numbered anew for each snapshot. Whoever keeps one to look
// up NodeIDs later has to drop it when the page shows another document.
type Snapshot struct {
	Nodes    []*SemanticNode
	doc      *dom.Document
	elements map[int]*dom.Element
}

// NewSnapshot builds the semantic tree of doc down to maxDepth, or to
// DefaultMaxDepth if that is not positive.
func NewSnapshot(doc *dom.Document, maxDepth int) *Snapshot {
	b := NewBuilder()
	nodes := CompressTree(b, b.Build(doc), maxDepth)
	return &Snapshot{Nodes: nodes, doc: doc, elements: b.NodeMap}
}

// String returns the tree as indented text. It is empty if the document has
// nothing to show.
func (s *Snapshot) String() string {
	var sb strings.Builder
	for _, n := range s.Nodes {
		sb.WriteString(n.Format(0))
	}
	return sb.String()
}

// Element returns the element that a NodeID stands for, if it is still in the
// document. A nil Snapshot has none.
func (s *Snapshot) Element(id int) (*dom.Element, error) {
	if s == nil || s.elements[id] == nil {
		return nil, ErrUnknownNode
	}
	el := s.elements[id]
	if !s.doc.IsConnected(el) {
		return nil, ErrNodeGone
	}
	return el, nil
}

// ParseNodeSelector returns the NodeID of a selector such as "node:12". ok is
// false for every other selector.
func ParseNodeSelector(selector string) (id int, ok bool) {
	number, ok := strings.CutPrefix(selector, "node:")
	if !ok {
		return 0, false
	}
	id, err := strconv.Atoi(number)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}
