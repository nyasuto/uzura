package mcp

import (
	"context"
	"encoding/json"

	"github.com/nyasuto/uzura/internal/dom"
)

const defaultQueryLimit = 100

// QueryParams represents the arguments for the query tool.
type QueryParams struct {
	PageRef
	Selector  string `json:"selector"`
	Attribute string `json:"attribute,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
}

// QueryResponse wraps query results with pagination info.
type QueryResponse struct {
	Total    int           `json:"total"`
	Returned int           `json:"returned"`
	Offset   int           `json:"offset"`
	Results  []QueryResult `json:"results"`
}

// QueryResult represents a single matched element.
type QueryResult struct {
	Text      string `json:"text"`
	Value     string `json:"value,omitempty"`
	OuterHTML string `json:"outerHTML"`
}

// QueryTool returns the tool definition for the query tool.
func QueryTool() Tool {
	return Tool{
		Name:        "query",
		Description: "CSSセレクターで要素を検索し、テキストや属性を返す",
		InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {
		` + pageProperties + `,
		"selector": {
			"type": "string",
			"description": "CSSセレクター"
		},
		"attribute": {
			"type": "string",
			"description": "取得する属性名（省略時はtextContent）"
		},
		"limit": {
			"type": "integer",
			"description": "返却する最大件数（デフォルト: 100）"
		},
		"offset": {
			"type": "integer",
			"description": "結果のオフセット（ページネーション用、デフォルト: 0）"
		}
	},
	"required": ["selector"]
}`),
	}
}

// RegisterQueryTool registers the query tool with its handler on the server.
func RegisterQueryTool(s *Server) {
	s.Tools.RegisterWithHandler(QueryTool(), func(arguments json.RawMessage) (*ToolCallResult, error) {
		return handleQuery(s.Session, arguments)
	})
}

func handleQuery(session *PageSession, arguments json.RawMessage) (*ToolCallResult, error) {
	var params QueryParams
	if err := json.Unmarshal(arguments, &params); err != nil {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if err := params.validate(); err != nil {
		return nil, err
	}
	if params.Selector == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "selector is required"}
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

	elements, err := doc.DocumentElement().QuerySelectorAll(params.Selector)
	if err != nil {
		return errorResult("selector error: %s", err), nil
	}

	total := len(elements)

	// Apply default limit
	limit := params.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	offset := params.Offset
	if offset < 0 {
		offset = 0
	}

	// Slice elements by offset/limit
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	sliced := elements[offset:end]

	results := make([]QueryResult, 0, len(sliced))
	for _, el := range sliced {
		qr := QueryResult{
			Text:      el.TextContent(),
			OuterHTML: dom.OuterHTML(el),
		}
		if params.Attribute != "" {
			qr.Value = el.GetAttribute(params.Attribute)
		}
		results = append(results, qr)
	}

	resp := QueryResponse{
		Total:    total,
		Returned: len(results),
		Offset:   offset,
		Results:  results,
	}

	data, err := json.Marshal(resp)
	if err != nil {
		return errorResult("marshal error: %s", err), nil
	}

	return contentResult(openNotice(params.PageRef, p), string(data)), nil
}
