package cdp

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

// defaultAddr is reachable only from this machine.
const defaultAddr = "127.0.0.1:9222"

// Server is a CDP WebSocket server.
type Server struct {
	mu              sync.RWMutex
	handlers        map[string]Handler
	sessionHandlers map[string]SessionHandler
	sessions        []*Session
	scopes          map[string]*handlerScope // sessionId → per-target handlers
	addr            string
	listener        net.Listener
	srv             *http.Server

	// Browser metadata for discovery endpoints.
	browserVersion  string
	protocolVersion string
	userAgent       string
	webSocketURL    string
	debugLog        bool
}

// ServerOption configures a Server.
type ServerOption func(*Server)

// WithAddr sets the listen address (default "127.0.0.1:9222").
// The server has no authentication: anyone who can reach the address can
// control the browser.
func WithAddr(addr string) ServerOption {
	return func(s *Server) { s.addr = addr }
}

// WithBrowserVersion sets the browser version string.
func WithBrowserVersion(v string) ServerOption {
	return func(s *Server) { s.browserVersion = v }
}

// WithDebugLog enables debug logging to stderr.
func WithDebugLog(enable bool) ServerOption {
	return func(s *Server) { s.debugLog = enable }
}

// NewServer creates a CDP server with the given options.
func NewServer(opts ...ServerOption) *Server {
	s := &Server{
		handlers:        make(map[string]Handler),
		sessionHandlers: make(map[string]SessionHandler),
		scopes:          make(map[string]*handlerScope),
		addr:            defaultAddr,
		browserVersion:  "Uzura/dev",
		protocolVersion: "1.3",
		userAgent:       "Uzura",
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Handle registers a handler for a CDP method (e.g. "Page.navigate").
func (s *Server) Handle(method string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[method] = h
}

// HandleSession registers a session-aware handler for a CDP method.
// Session handlers have access to the client connection for pushing events.
func (s *Server) HandleSession(method string, h SessionHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionHandlers[method] = h
}

// Start begins listening. It returns once the listener is ready.
// Use Shutdown to stop the server.
func (s *Server) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", s.handleVersion)
	mux.HandleFunc("/json/list", s.handleList)
	mux.HandleFunc("/json", s.handleList)
	mux.HandleFunc("/json/protocol", s.handleProtocol)
	mux.HandleFunc("/devtools/page/", s.handleWebSocket)

	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("cdp listen: %w", err)
	}
	s.listener = ln
	s.webSocketURL = fmt.Sprintf("ws://%s/devtools/page/default", ln.Addr().String())

	s.srv = &http.Server{Handler: s.checkHost(mux)}
	go func() {
		_ = s.srv.Serve(ln)
	}()
	return nil
}

// Addr returns the listener address, available after Start.
func (s *Server) Addr() string {
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// Shutdown gracefully stops the server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.srv == nil {
		return nil
	}
	return s.srv.Shutdown(ctx)
}

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	// With no options, Accept refuses a request whose Origin is another site.
	// Puppeteer, Playwright and chromedp send no Origin and are let through.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	ctx := r.Context()
	sess := newSession(ctx, conn)
	s.addSession(sess)
	defer s.removeSession(sess)

	var lastInput chan struct{} // closed when the latest input was handled
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}

		var req Request
		if err := json.Unmarshal(data, &req); err != nil {
			resp := Response{
				Error: &RPCError{Code: -32700, Message: "parse error"},
			}
			_ = sess.WriteJSON(resp)
			continue
		}

		// Dispatch in a goroutine so long-running handlers
		// (e.g. Page.navigate with request interception) do not
		// block the read loop from processing other messages.
		if !strings.HasPrefix(req.Method, "Input.") {
			go s.handle(sess, req)
			continue
		}
		// Clients send the parts of a click without waiting in between, so
		// input is handled in the order it arrives.
		previous, done := lastInput, make(chan struct{})
		lastInput = done
		go func() {
			defer close(done)
			if previous != nil {
				<-previous
			}
			s.handle(sess, req)
		}()
	}
}

// handle runs one request and sends the response, then the events it caused.
func (s *Server) handle(sess *Session, req Request) {
	resp, events := s.dispatch(sess, req)
	resp.SessionID = req.SessionID
	messages := []interface{}{resp}
	for _, evt := range events {
		if evt.SessionID == "" {
			evt.SessionID = req.SessionID
		}
		messages = append(messages, evt)
	}
	_ = sess.WriteJSON(messages...)
}

func (s *Server) addSession(sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = append(s.sessions, sess)
}

func (s *Server) removeSession(sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, se := range s.sessions {
		if se == sess {
			s.sessions = append(s.sessions[:i], s.sessions[i+1:]...)
			return
		}
	}
}

// RegisterScope creates a handler scope for the given session ID.
// Methods registered on the scope take precedence over global handlers
// when a request carries that sessionId.
func (s *Server) RegisterScope(sessionID string) *handlerScope {
	sc := newHandlerScope()
	s.mu.Lock()
	s.scopes[sessionID] = sc
	s.mu.Unlock()
	return sc
}

// RemoveScope removes the handler scope for the given session ID.
func (s *Server) RemoveScope(sessionID string) {
	s.mu.Lock()
	if sc, ok := s.scopes[sessionID]; ok {
		close(sc.removed)
		delete(s.scopes, sessionID)
	}
	s.mu.Unlock()
}

// HasScope returns true if a scope exists for the given session ID.
func (s *Server) HasScope(sessionID string) bool {
	s.mu.RLock()
	_, ok := s.scopes[sessionID]
	s.mu.RUnlock()
	return ok
}

// Broadcast sends an event to all connected sessions.
func (s *Server) Broadcast(method string, params interface{}) {
	s.mu.RLock()
	sessions := make([]*Session, len(s.sessions))
	copy(sessions, s.sessions)
	s.mu.RUnlock()

	for _, sess := range sessions {
		_ = sess.SendEvent(method, params)
	}
}

// dispatch calls the handler for req. A panic in there, which can come from
// deep inside the engine, costs this request and not the other pages.
func (s *Server) dispatch(sess *Session, req Request) (resp Response, events []Event) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[CDP] %s failed: %v\n%s", req.Method, r, debug.Stack())
			resp = Response{ID: req.ID, Error: &RPCError{Code: -32603, Message: "internal error"}}
			events = nil
		}
	}()
	if s.debugLog {
		log.Printf("[CDP] → %s (id=%d session=%q)", req.Method, req.ID, req.SessionID)
	}

	// If the request has a sessionId, try the per-target scope first.
	if req.SessionID != "" {
		s.mu.RLock()
		sc, scOK := s.scopes[req.SessionID]
		s.mu.RUnlock()

		if !scOK {
			return Response{
				ID:    req.ID,
				Error: &RPCError{Code: -32001, Message: fmt.Sprintf("session not found: %s", req.SessionID)},
			}, nil
		}

		h, sh, found := sc.lookup(req.Method)
		if found {
			if sh != nil {
				result, events, err := sh(sess.target(req.SessionID, sc.removed), req.Params)
				if err != nil {
					return Response{
						ID:    req.ID,
						Error: &RPCError{Code: -32000, Message: err.Error()},
					}, events
				}
				return Response{ID: req.ID, Result: result}, events
			}
			result, err := h(req.Params)
			if err != nil {
				return Response{
					ID:    req.ID,
					Error: &RPCError{Code: -32000, Message: err.Error()},
				}, nil
			}
			return Response{ID: req.ID, Result: result}, nil
		}
		// Fall through to global handlers for methods not in scope
		// (e.g. Target domain methods, stubs).
	}

	// Check global handlers.
	s.mu.RLock()
	sh, shOK := s.sessionHandlers[req.Method]
	h, hOK := s.handlers[req.Method]
	s.mu.RUnlock()

	if shOK {
		result, events, err := sh(sess, req.Params)
		if err != nil {
			return Response{
				ID:    req.ID,
				Error: &RPCError{Code: -32000, Message: err.Error()},
			}, events
		}
		return Response{ID: req.ID, Result: result}, events
	}

	if hOK {
		result, err := h(req.Params)
		if err != nil {
			return Response{
				ID:    req.ID,
				Error: &RPCError{Code: -32000, Message: err.Error()},
			}, nil
		}
		return Response{ID: req.ID, Result: result}, nil
	}

	return Response{
		ID:    req.ID,
		Error: &RPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
	}, nil
}
