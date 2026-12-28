package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/page"
)

// InteractParams represents the arguments for the interact tool.
type InteractParams struct {
	URL      string `json:"url"`
	Selector string `json:"selector"`
	Action   string `json:"action"`
	Value    string `json:"value,omitempty"`
	JS       bool   `json:"js,omitempty"`
}

// InteractTool returns the tool definition for the interact tool.
func InteractTool() Tool {
	return Tool{
		Name:        "interact",
		Description: "ページ上の要素をクリック、フォーム入力、またはフォーム送信する。リンクや送信ボタンで別のページへ移動した場合は navigated に移動先のURLを返すので、続きはそのURLを指定する。必須項目が空など、ページの入力条件を満たさないフォームは送信せず、項目ごとの理由をエラーで返す",
		InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {
		"url": {
			"type": "string",
			"description": "対象ページのURL"
		},
		"selector": {
			"type": "string",
			"description": "操作対象のCSSセレクター"
		},
		"action": {
			"type": "string",
			"enum": ["click", "fill", "submit"],
			"description": "実行するアクション。submit は要素が属するフォームを送信する（Enterキーに相当）"
		},
		"value": {
			"type": "string",
			"description": "fill時の入力値"
		},
		` + jsProperty + `
	},
	"required": ["url", "selector", "action"]
}`),
	}
}

// RegisterInteractTool registers the interact tool with its handler on the server.
func RegisterInteractTool(s *Server) {
	s.Tools.RegisterWithHandler(InteractTool(), func(arguments json.RawMessage) (*ToolCallResult, error) {
		return handleInteract(s.Session, arguments)
	})
}

func handleInteract(session *PageSession, arguments json.RawMessage) (*ToolCallResult, error) {
	var params InteractParams
	if err := json.Unmarshal(arguments, &params); err != nil {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if params.URL == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "url is required"}
	}
	if params.Selector == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "selector is required"}
	}
	switch params.Action {
	case "click", "fill", "submit":
	default:
		return nil, &RPCError{Code: CodeInvalidParams, Message: "action must be 'click', 'fill' or 'submit'"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), browseTimeout)
	defer cancel()

	key := pageKey{url: params.URL, js: params.JS}
	p, err := session.GetOrNavigate(ctx, key)
	if err != nil {
		return &ToolCallResult{
			Content: []ToolContent{{Type: "text", Text: fmt.Sprintf("error: %s", err)}},
			IsError: true,
		}, nil
	}

	doc := p.Document()
	if doc == nil {
		return &ToolCallResult{
			Content: []ToolContent{{Type: "text", Text: "error: no document loaded"}},
			IsError: true,
		}, nil
	}

	var el *dom.Element

	// Support "node:N" syntax for semantic tree NodeID-based selection
	if nodeID, ok := parseNodeSelector(params.Selector); ok {
		el = session.GetNodeByID(p, nodeID)
		if el == nil {
			return &ToolCallResult{
				Content: []ToolContent{{Type: "text", Text: fmt.Sprintf("no element for node ID: %d (run semantic_tree first, with the same url and js)", nodeID)}},
				IsError: true,
			}, nil
		}
	} else {
		var err error
		el, err = doc.DocumentElement().QuerySelector(params.Selector)
		if err != nil {
			return &ToolCallResult{
				Content: []ToolContent{{Type: "text", Text: fmt.Sprintf("selector error: %s", err)}},
				IsError: true,
			}, nil
		}
		if el == nil {
			return &ToolCallResult{
				Content: []ToolContent{{Type: "text", Text: fmt.Sprintf("no element matches selector: %s", params.Selector)}},
				IsError: true,
			}, nil
		}
	}

	var navigated bool
	var done string
	switch params.Action {
	case "click":
		done = "clicked"
		navigated, err = p.Click(ctx, el)
	case "fill":
		done = "filled"
		navigated, err = p.Fill(ctx, el, params.Value)
	case "submit":
		done = "submitted"
		navigated, err = p.Submit(ctx, el)
	}
	if err != nil {
		return &ToolCallResult{
			Content: []ToolContent{{Type: "text", Text: fmt.Sprintf("%s error: %s", params.Action, err)}},
			IsError: true,
		}, nil
	}
	if navigated {
		session.Moved(key, p)
		done += "\n" + describeNavigation(key, p)
	} else if params.Action == "submit" {
		done = "not submitted: the page handled or canceled the submission"
	}
	return &ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: done}},
	}, nil
}

// describeNavigation tells the caller where the page opened as key went. The
// URL, and js if it is listed, are to be passed to the next tool call.
func describeNavigation(key pageKey, p *page.Page) string {
	title := ""
	if doc := p.Document(); doc != nil {
		title = strings.TrimSpace(doc.Title())
	}
	js := ""
	if key.js {
		js = "\njs: true"
	}
	lines := []string{fmt.Sprintf("navigated: %s%s\nstatus: %d\ntitle: %s", p.URL(), js, p.ResponseStatusCode(), title)}
	return strings.Join(append(lines, unreadableReasons(key, p)...), "\n")
}

// parseNodeSelector parses a "node:N" selector and returns the NodeID.
// Returns (id, true) if valid, or (0, false) if not a node selector.
func parseNodeSelector(selector string) (int, bool) {
	if !strings.HasPrefix(selector, "node:") {
		return 0, false
	}
	idStr := strings.TrimPrefix(selector, "node:")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}
