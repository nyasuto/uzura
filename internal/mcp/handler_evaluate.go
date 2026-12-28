package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nyasuto/uzura/internal/markdown"
)

// EvaluateParams represents the arguments for the evaluate tool.
type EvaluateParams struct {
	PageRef
	Script string `json:"script"`
	Format string `json:"format,omitempty"`
}

// EvaluateTool returns the tool definition for the evaluate tool.
func EvaluateTool() Tool {
	return Tool{
		Name:        "evaluate",
		Description: "ページ上でJavaScriptを実行して結果を返す。渡した script は js の指定に関係なく実行する。format=markdownでJS実行後のDOMからmarkdownを再生成",
		InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {
		` + pageProperties + `,
		"script": {
			"type": "string",
			"description": "実行するJavaScript式"
		},
		"format": {
			"type": "string",
			"enum": ["result", "markdown"],
			"description": "出力形式。result=JS実行結果（デフォルト）、markdown=JS実行後のDOMからmarkdown生成"
		}
	},
	"required": ["script"]
}`),
	}
}

// RegisterEvaluateTool registers the evaluate tool with its handler on the server.
func RegisterEvaluateTool(s *Server) {
	s.Tools.RegisterWithHandler(EvaluateTool(), func(arguments json.RawMessage) (*ToolCallResult, error) {
		return handleEvaluate(s.Session, arguments)
	})
}

func handleEvaluate(session *PageSession, arguments json.RawMessage) (*ToolCallResult, error) {
	var params EvaluateParams
	if err := json.Unmarshal(arguments, &params); err != nil {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if err := params.validate(); err != nil {
		return nil, err
	}
	if params.Script == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "script is required"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), browseTimeout)
	defer cancel()

	p, err := session.Open(ctx, params.PageRef)
	if err != nil {
		return errorResult("error: %s", err), nil
	}

	var val any
	var navigated bool
	err = session.Act(p, func() (err error) {
		val, navigated, err = p.Evaluate(ctx, params.Script)
		return err
	})
	if err != nil {
		return errorResult("js error: %s", err), nil
	}

	notice := openNotice(params.PageRef, p)
	if navigated {
		notice = describeNavigation(params.PageRef, p)
	}

	// If markdown format requested, regenerate markdown from the post-JS DOM
	if params.Format == "markdown" {
		doc := p.Document()
		if doc == nil {
			return errorResult("error: no document after evaluation"), nil
		}
		md := markdown.RenderWithFallback(doc, p.URL())
		return contentResult(notice, md), nil
	}

	text := fmt.Sprintf("%v", val)
	if navigated {
		return contentResult("", text+"\n"+notice), nil
	}
	return contentResult(notice, text), nil
}
