package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/markdown"
)

const browseTimeout = 30 * time.Second

// defaultMaxLength is the default maximum output size in bytes (~100KB).
const defaultMaxLength = 100 * 1024

// BrowseParams represents the arguments for the browse tool.
type BrowseParams struct {
	URL       string `json:"url"`
	Format    string `json:"format,omitempty"`
	MaxLength int    `json:"max_length,omitempty"`
	JS        bool   `json:"js,omitempty"`
	Reload    bool   `json:"reload,omitempty"`
}

// RegisterBrowseTool registers the browse tool with its handler on the server.
func RegisterBrowseTool(s *Server) {
	s.Tools.RegisterWithHandler(BrowseTool(), func(arguments json.RawMessage) (*ToolCallResult, error) {
		return handleBrowse(s.Session, arguments)
	})
}

func handleBrowse(session *PageSession, arguments json.RawMessage) (*ToolCallResult, error) {
	var params BrowseParams
	if err := json.Unmarshal(arguments, &params); err != nil {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if params.URL == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "url is required"}
	}
	if params.Format == "" {
		params.Format = "text"
	}

	ctx, cancel := context.WithTimeout(context.Background(), browseTimeout)
	defer cancel()

	key := pageKey{url: params.URL, js: params.JS}
	cached := !params.Reload && session.GetCached(key) != nil
	open := session.GetOrNavigate
	if params.Reload {
		open = session.Reload
	}
	p, err := open(ctx, key)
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

	var output string
	switch params.Format {
	case "html":
		output = dom.Serialize(doc)
	case "json":
		output = serializeDocJSON(doc)
	case "markdown":
		output = markdown.RenderWithFallback(doc, p.URL())
	default: // "text"
		output = dom.CleanTextContent(doc.DocumentElement())
	}

	// Apply default max length if not specified
	maxLen := params.MaxLength
	if maxLen <= 0 {
		maxLen = defaultMaxLength
	}
	if len(output) > maxLen {
		output = output[:maxLen] + "\n\n[truncated]"
	}

	notice := openNotice(key, p)
	if cached {
		age := time.Since(p.LoadedAt()).Round(time.Second)
		notice = strings.TrimSuffix(fmt.Sprintf("cached: loaded %s ago\n%s", age, notice), "\n")
	}
	return contentResult(notice, output), nil
}

func serializeDocJSON(doc *dom.Document) string {
	result := docToMap(doc.DocumentElement())
	data, err := json.Marshal(result)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return string(data)
}

func docToMap(n dom.Node) map[string]any {
	m := map[string]any{
		"nodeName": n.NodeName(),
	}

	if el, ok := n.(*dom.Element); ok {
		attrs := el.Attributes()
		if len(attrs) > 0 {
			attrMap := make(map[string]string, len(attrs))
			for _, a := range attrs {
				attrMap[a.Key] = a.Val
			}
			m["attributes"] = attrMap
		}
	}

	if n.NodeType() == dom.TextNode {
		m["text"] = n.TextContent()
		return m
	}

	children := n.ChildNodes()
	if len(children) > 0 {
		kids := make([]map[string]any, 0, len(children))
		for _, child := range children {
			kids = append(kids, docToMap(child))
		}
		m["children"] = kids
	}
	return m
}
