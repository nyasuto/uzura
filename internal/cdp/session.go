package cdp

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/coder/websocket"
)

// Session represents an active CDP client connection.
// It provides the ability to push events to the client.
type Session struct {
	*connection
	id       string          // of the target session, or "" for the connection itself
	detached <-chan struct{} // closed when the client detaches the target session
}

// connection is shared by the sessions that a client has on it.
type connection struct {
	conn *websocket.Conn
	ctx  context.Context
	mu   sync.Mutex
}

// newSession creates a session wrapping a WebSocket connection.
func newSession(ctx context.Context, conn *websocket.Conn) *Session {
	return &Session{connection: &connection{conn: conn, ctx: ctx}}
}

// target returns the session with the given ID on the same connection. Its
// events carry the ID, without which clients cannot tell the page.
func (s *Session) target(id string, detached <-chan struct{}) *Session {
	return &Session{connection: s.connection, id: id, detached: detached}
}

// SendEvent pushes a CDP event to the connected client.
func (s *Session) SendEvent(method string, params interface{}) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return s.WriteJSON(Event{Method: method, Params: data, SessionID: s.id})
}

// WriteJSON sends each message as JSON. Nothing that other goroutines send can
// get in between, so a client that has the answer to a later request also has
// the events that belong to this one.
func (s *Session) WriteJSON(messages ...interface{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range messages {
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if err := s.conn.Write(s.ctx, websocket.MessageText, data); err != nil {
			return err
		}
	}
	return nil
}

// SessionHandler processes a CDP method call with access to the session.
// It returns a result, optional post-response events, and an error.
type SessionHandler func(session *Session, params json.RawMessage) (json.RawMessage, []Event, error)
