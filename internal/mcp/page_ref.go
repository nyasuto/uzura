package mcp

import "fmt"

// PageRef is how the arguments of a tool name the page to work on: the ID that
// browse returned, or a URL and whether the scripts of the page run.
type PageRef struct {
	PageID string `json:"page_id,omitempty"`
	URL    string `json:"url,omitempty"`
	JS     bool   `json:"js,omitempty"`
}

func (r PageRef) validate() error {
	if r.PageID == "" && r.URL == "" {
		return &RPCError{Code: CodeInvalidParams, Message: "page_id or url is required"}
	}
	return nil
}

// jsProperty is the input that chooses between the static page and the page
// with its scripts running.
const jsProperty = `"js": {
			"type": "boolean",
			"default": false,
			"description": "ページ内の script と onclick などを実行する。false で内容が足りないときだけ true にする。url で続けるときは同じ値を渡す（page_id なら不要）"
		}`

// pageProperties are the inputs with which the tools other than browse name a
// page. The schema cannot say that one of page_id and url is required: the
// Claude API does not accept anyOf at the top level of a schema.
const pageProperties = `"page_id": {
			"type": "string",
			"description": "browse が返したID。url の代わりに渡す"
		},
		"url": {
			"type": "string",
			"description": "対象ページのURL"
		},
		` + jsProperty

// errorResult reports a failure to the model, which may be able to correct it.
func errorResult(format string, args ...any) *ToolCallResult {
	return &ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: fmt.Sprintf(format, args...)}},
		IsError: true,
	}
}
