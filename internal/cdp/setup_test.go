package cdp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nyasuto/uzura/internal/cdp"
)

// Page scripts run only if enabled, on the initial page and on pages that a
// client opens.
func TestSetupEnableScripts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>static</title><script>document.title = "ran"</script>`)
	}))
	defer srv.Close()

	for _, tt := range []struct {
		enable bool
		want   string
	}{{false, "static"}, {true, "ran"}} {
		t.Run(tt.want, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			s := cdp.NewServer(cdp.WithAddr("127.0.0.1:0"))
			initial := cdp.Setup(s, cdp.SetupOptions{EnableScripts: tt.enable})
			if err := s.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Shutdown(context.Background()) }()

			if err := initial.Navigate(ctx, srv.URL); err != nil {
				t.Fatal(err)
			}
			if got := initial.Document().Title(); got != tt.want {
				t.Errorf("initial page: title = %q, want %q", got, tt.want)
			}

			conn := dialWS(t, ctx, s.Addr())
			defer conn.Close(websocket.StatusNormalClosure, "")
			sendRPC(t, ctx, conn, map[string]any{"id": 1, "method": "Target.createTarget", "params": map[string]any{"url": "about:blank"}})
			var session string
			for session == "" {
				var msg struct {
					Method string `json:"method"`
					Params struct {
						SessionID string `json:"sessionId"`
					} `json:"params"`
				}
				if err := json.Unmarshal(readRPC(t, ctx, conn), &msg); err != nil {
					t.Fatal(err)
				}
				if msg.Method == "Target.attachedToTarget" {
					session = msg.Params.SessionID
				}
			}
			sendRPC(t, ctx, conn, map[string]any{"id": 2, "sessionId": session, "method": "Page.navigate", "params": map[string]any{"url": srv.URL}})
			readResponseByID(t, ctx, conn, 2)
			sendRPC(t, ctx, conn, map[string]any{"id": 3, "sessionId": session, "method": "Runtime.evaluate", "params": map[string]any{"expression": "document.title"}})
			var title struct {
				Result struct {
					Result struct {
						Value string `json:"value"`
					} `json:"result"`
				} `json:"result"`
			}
			if err := json.Unmarshal(readResponseByID(t, ctx, conn, 3), &title); err != nil {
				t.Fatal(err)
			}
			if got := title.Result.Result.Value; got != tt.want {
				t.Errorf("opened page: title = %q, want %q", got, tt.want)
			}
		})
	}
}
