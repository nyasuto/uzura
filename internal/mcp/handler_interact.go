package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nyasuto/uzura/internal/dom"
)

// InteractParams represents the arguments for the interact tool.
type InteractParams struct {
	PageRef
	Selector string `json:"selector"`
	Action   string `json:"action"`
	Value    string `json:"value,omitempty"`
}

// InteractTool returns the tool definition for the interact tool.
func InteractTool() Tool {
	return Tool{
		Name:        "interact",
		Description: "ページ上の要素をクリック、フォーム入力、またはフォーム送信する。リンクや送信ボタンで別のページへ移動した場合は navigated に移動先のURLを返す。続きは同じ page_id か、移動先のURLで操作する。必須項目が空など、ページの入力条件を満たさないフォームは送信せず、項目ごとの理由をエラーで返す",
		InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {
		` + pageProperties + `,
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
		}
	},
	"required": ["selector", "action"]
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
	if err := params.validate(); err != nil {
		return nil, err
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

	p, err := session.Open(ctx, params.PageRef)
	if err != nil {
		return errorResult("error: %s", err), nil
	}

	doc := p.Document()
	if doc == nil {
		return errorResult("error: no document loaded"), nil
	}

	var el *dom.Element

	// Support "node:N" syntax for semantic tree NodeID-based selection
	if nodeID, ok := parseNodeSelector(params.Selector); ok {
		el = session.GetNodeByID(p, nodeID)
		if el == nil {
			return errorResult("no element for node ID: %d (run semantic_tree first, on the same page)", nodeID), nil
		}
	} else {
		el, err = doc.DocumentElement().QuerySelector(params.Selector)
		if err != nil {
			return errorResult("selector error: %s", err), nil
		}
		if el == nil {
			return errorResult("no element matches selector: %s", params.Selector), nil
		}
	}

	var navigated bool
	var done string
	err = session.Act(p, func() (err error) {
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
		return err
	})
	if err != nil {
		return errorResult("%s error: %s", params.Action, err), nil
	}
	if navigated {
		done += "\n" + describeNavigation(params.PageRef, p)
	} else if params.Action == "submit" {
		done = "not submitted: the page handled or canceled the submission"
	}
	return &ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: done}},
	}, nil
}

// describeNavigation tells the caller where p went. A caller that names pages
// by URL is to pass this one, and js if it is listed, to the next tool call.
func describeNavigation(ref PageRef, p *heldPage) string {
	title := ""
	if doc := p.Document(); doc != nil {
		title = strings.TrimSpace(doc.Title())
	}
	js := ""
	if ref.PageID == "" && ref.JS {
		js = "\njs: true"
	}
	lines := []string{fmt.Sprintf("navigated: %s%s\nstatus: %d\ntitle: %s", p.URL(), js, p.ResponseStatusCode(), title)}
	return strings.Join(append(lines, unreadableReasons(p)...), "\n")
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
