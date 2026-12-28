package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nyasuto/uzura/internal/semantic"
)

// SemanticTreeParams represents arguments for the semantic_tree tool.
type SemanticTreeParams struct {
	PageRef
	MaxDepth int `json:"max_depth,omitempty"`
}

// SemanticTreeTool returns the tool definition for semantic_tree.
func SemanticTreeTool() Tool {
	return Tool{
		Name:        "semantic_tree",
		Description: "ページの論理構造を操作可能な要素付きで返す",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				` + pageProperties + `,
				"max_depth": {
					"type": "integer",
					"default": 10,
					"description": "ツリーの最大深さ"
				}
			}
		}`),
	}
}

// RegisterSemanticTreeTool registers the semantic_tree tool with its handler.
func RegisterSemanticTreeTool(s *Server) {
	s.Tools.RegisterWithHandler(SemanticTreeTool(), func(arguments json.RawMessage) (*ToolCallResult, error) {
		return handleSemanticTree(s.Session, arguments)
	})
}

func handleSemanticTree(session *PageSession, arguments json.RawMessage) (*ToolCallResult, error) {
	var params SemanticTreeParams
	if err := json.Unmarshal(arguments, &params); err != nil {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}

	if err := params.validate(); err != nil {
		return nil, err
	}
	if params.MaxDepth <= 0 {
		params.MaxDepth = semantic.DefaultMaxDepth
	}

	ctx, cancel := context.WithTimeout(context.Background(), browseTimeout)
	defer cancel()

	p, err := session.Open(ctx, params.PageRef)
	if err != nil {
		return errorResult("error: %s", err), nil
	}

	doc := p.Document()
	if doc == nil {
		return errorResult("error: no document loaded"), nil
	}

	builder := semantic.NewBuilder()
	nodes := builder.Build(doc)
	nodes = semantic.CompressTree(builder, nodes, params.MaxDepth)

	// Store NodeMap in session for interact tool to use
	session.SetNodeMap(p, builder.NodeMap)

	var sb strings.Builder
	for _, n := range nodes {
		sb.WriteString(n.Format(0))
	}

	output := sb.String()
	if output == "" {
		output = "(no semantic structure found)"
	}

	return contentResult(openNotice(params.PageRef, p), output), nil
}
