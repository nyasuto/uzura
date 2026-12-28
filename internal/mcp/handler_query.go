package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

const defaultQueryLimit = 100

// QueryParams represents the arguments for the query tool.
type QueryParams struct {
	PageRef
	Selector  string `json:"selector"`
	Attribute string `json:"attribute,omitempty"`
	HTML      bool   `json:"html,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
}

// QueryResponse wraps query results with pagination info.
type QueryResponse struct {
	Total    int           `json:"total"`
	Returned int           `json:"returned"`
	Offset   int           `json:"offset"`
	Results  []QueryResult `json:"results"`
	Hint     string        `json:"hint,omitempty"` // what the page has if nothing matched
}

// QueryResult represents a single matched element.
type QueryResult struct {
	Text      string  `json:"text"`
	Value     *string `json:"value,omitempty"` // nil if the element lacks the attribute
	OuterHTML string  `json:"outerHTML,omitempty"`
}

// QueryTool returns the tool definition for the query tool.
func QueryTool() Tool {
	return Tool{
		Name:        "query",
		Description: "要素を検索し、テキストや属性を返す。1件も一致しないときは、近い要素を hint に返す",
		InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {
		` + pageProperties + `,
		"selector": {
			"type": "string",
			"description": "CSSセレクター、または semantic_tree が返したID（[link#12] なら node:12）"
		},
		"attribute": {
			"type": "string",
			"description": "取得する属性名。text に加えて value に返す"
		},
		"html": {
			"type": "boolean",
			"default": false,
			"description": "outerHTML も返す。属性名や中の構造を調べるときに使う"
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
	if params.Selector == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "selector is required"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), browseTimeout)
	defer cancel()

	p, err := session.Open(ctx, params.PageRef)
	if err != nil {
		return errorResult("error: %s", err), nil
	}

	elements, err := session.FindElements(p, params.Selector)
	if err != nil {
		return errorResult("%s", err), nil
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
	sliced := elements[offset:]
	sliced = sliced[:min(limit, len(sliced))]

	results := make([]QueryResult, 0, len(sliced))
	for _, el := range sliced {
		qr := QueryResult{Text: queryText(el)}
		if params.HTML {
			qr.OuterHTML = dom.OuterHTML(el)
		}
		if params.Attribute != "" && el.HasAttribute(params.Attribute) {
			value := el.GetAttribute(params.Attribute)
			qr.Value = &value
		}
		results = append(results, qr)
	}

	resp := QueryResponse{
		Total:    total,
		Returned: len(results),
		Offset:   offset,
		Results:  results,
	}

	if total == 0 {
		resp.Hint = queryHint(p.Document(), params.Selector)
	}

	// json.Marshal would write each < of the HTML as \u003c.
	var data strings.Builder
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(resp); err != nil {
		return errorResult("marshal error: %s", err), nil
	}

	return contentResult(openNotice(params.PageRef, p), strings.TrimSuffix(data.String(), "\n")), nil
}

// queryText returns the text of el as browse does. Scripts stay as they are,
// because line breaks matter in them. If all of the text is hidden, as in an
// icon link, it is returned rather than none.
func queryText(el *dom.Element) string {
	switch el.LocalName() {
	case "script", "style":
		return el.TextContent()
	}
	if text := dom.CleanTextContent(el); text != "" {
		return text
	}
	return dom.CleanTextLine(el, dom.LineOptions{Hidden: true})
}
