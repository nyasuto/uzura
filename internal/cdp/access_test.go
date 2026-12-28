package cdp_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nyasuto/uzura/internal/cdp"
)

func serverPort(t *testing.T, s *cdp.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(s.Addr())
	if err != nil {
		t.Fatalf("split %q: %v", s.Addr(), err)
	}
	return port
}

func TestDefaultAddrIsLoopback(t *testing.T) {
	s := cdp.NewServer()
	if err := s.Start(context.Background()); err != nil {
		t.Skipf("default port is in use: %v", err)
	}
	defer s.Shutdown(context.Background()) //nolint:errcheck // test cleanup

	host, _, err := net.SplitHostPort(s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		t.Errorf("default listen address = %s, want loopback", s.Addr())
	}
}

func TestHostHeaderCheck(t *testing.T) {
	s := startTestServer(t, cdp.WithAddr("127.0.0.1:0"))
	port := serverPort(t, s)

	tests := []struct {
		host string
		want int
	}{
		{"127.0.0.1:" + port, http.StatusOK},
		{"localhost:" + port, http.StatusOK},
		{"LOCALHOST", http.StatusOK},
		{"[::1]:" + port, http.StatusOK},
		{"[::1]", http.StatusOK},
		{"192.0.2.10:" + port, http.StatusOK},
		{"evil.example:" + port, http.StatusForbidden},
		{"localhost.evil.example", http.StatusForbidden},
		{"127.0.0.1.evil.example", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://%s/json/version", s.Addr()), http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = tt.host
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

func TestWebSocketOriginCheck(t *testing.T) {
	s := startTestServer(t, cdp.WithAddr("127.0.0.1:0"))
	port := serverPort(t, s)

	tests := []struct {
		name   string
		host   string
		origin string
		wantOK bool
	}{
		{"no origin", "", "", true},
		{"same origin", "", "http://127.0.0.1:" + port, true},
		{"other site", "", "https://evil.example", false},
		{"other local port", "", "http://127.0.0.1:1", false},
		{"opaque origin", "", "null", false},
		{"rebound domain", "evil.example:" + port, "http://evil.example:" + port, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			opts := &websocket.DialOptions{Host: tt.host, HTTPHeader: http.Header{}}
			if tt.origin != "" {
				opts.HTTPHeader.Set("Origin", tt.origin)
			}
			conn, resp, err := websocket.Dial(ctx, fmt.Sprintf("ws://%s/devtools/page/default", s.Addr()), opts)
			if resp != nil && resp.Body != nil {
				defer resp.Body.Close()
			}
			if err == nil {
				conn.CloseNow() //nolint:errcheck // test cleanup
			}
			if (err == nil) != tt.wantOK {
				t.Errorf("dial error = %v, want success %v", err, tt.wantOK)
			}
		})
	}
}
