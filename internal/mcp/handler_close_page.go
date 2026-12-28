package mcp

import "encoding/json"

// ClosePageParams represents the arguments for the close_page tool.
type ClosePageParams struct {
	PageID string `json:"page_id"`
}

// ClosePageTool returns the tool definition for the close_page tool.
func ClosePageTool() Tool {
	return Tool{
		Name:        "close_page",
		Description: "保持しているページを閉じて、入力途中の値と Cookie を破棄する。使わないページは自動で閉じるので、ログイン状態を残したくないときなどに使う",
		InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {
		"page_id": {
			"type": "string",
			"description": "browse が返したページのID"
		}
	},
	"required": ["page_id"]
}`),
	}
}

// RegisterClosePageTool registers the close_page tool with its handler on the server.
func RegisterClosePageTool(s *Server) {
	s.Tools.RegisterWithHandler(ClosePageTool(), func(arguments json.RawMessage) (*ToolCallResult, error) {
		return handleClosePage(s.Session, arguments)
	})
}

func handleClosePage(session *PageSession, arguments json.RawMessage) (*ToolCallResult, error) {
	var params ClosePageParams
	if err := json.Unmarshal(arguments, &params); err != nil {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if params.PageID == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "page_id is required"}
	}
	if err := session.ClosePage(params.PageID); err != nil {
		return errorResult("error: %s", err), nil
	}
	return contentResult("", "closed"), nil
}
