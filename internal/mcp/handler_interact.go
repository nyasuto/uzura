package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nyasuto/uzura/internal/page"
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
			"description": "操作対象のCSSセレクター、または semantic_tree が返したID（node:12 の形）"
		},
		"action": {
			"type": "string",
			"enum": ["click", "fill", "submit"],
			"description": "実行するアクション。submit は要素が属するフォームを送信する（Enterキーに相当）"
		},
		"value": {
			"type": "string",
			"description": "fill時の入力値。選択欄には option の value を渡す。checkbox と radio は fill でなく click"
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

	el, err := session.FindElement(p, params.Selector)
	if err != nil {
		return errorResult("%s", err), nil
	}

	var navigated bool
	var done string
	err = session.Act(p, func(pg *page.Page) (err error) {
		switch params.Action {
		case "click":
			done = "clicked"
			navigated, err = pg.Click(ctx, el)
		case "fill":
			done = "filled"
			navigated, err = pg.Fill(ctx, el, params.Value)
		case "submit":
			done = "submitted"
			navigated, err = pg.Submit(ctx, el)
		}
		return err
	})
	if err != nil {
		return errorResult("%s error: %s", params.Action, err), nil
	}
	if navigated {
		done += "\n" + describeNavigation(params.PageRef, p)
	} else {
		if params.Action == "submit" {
			done = "not submitted: the page handled or canceled the submission"
		}
		done = strings.Join(append([]string{done}, strandedNotice(p)...), "\n")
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
	return strings.Join(append(lines, documentNotices(p)...), "\n")
}
