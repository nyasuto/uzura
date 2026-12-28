package mcp_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestSubprocess_InvalidFormIsNotSubmitted checks that the caller learns what
// to correct, and that the form goes through once that is done.
func TestSubprocess_InvalidFormIsNotSubmitted(t *testing.T) {
	var received atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<form method="post" action="/join"><input name="name" required>
			<input type="email" name="mail"><button>Join</button></form>`)
	})
	mux.HandleFunc("POST /join", func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		fmt.Fprintf(w, `<title>Welcome %s</title>`, r.FormValue("name"))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	p := startMCP(t)
	p.initialize(t)
	interact := func(action, selector, value string) (string, bool) {
		t.Helper()
		result := p.callTool(t, "interact", map[string]any{
			"url": ts.URL + "/", "action": action, "selector": selector, "value": value,
		})
		return result.Content[0].Text, result.IsError
	}

	interact("fill", `[name="mail"]`, "taro")
	for _, action := range []string{"click", "submit"} {
		text, isError := interact(action, "button", "")
		if !isError || !strings.Contains(text, `input[name="name"]: Please fill out this field.`) ||
			!strings.Contains(text, `input[name="mail"]: Please enter an email address.`) {
			t.Errorf("%s: error=%v\n%s", action, isError, text)
		}
	}
	if n := received.Load(); n != 0 {
		t.Fatalf("%d invalid forms were sent", n)
	}

	interact("fill", `[name="name"]`, "Taro")
	interact("fill", `[name="mail"]`, "taro@example.com")
	if text, isError := interact("submit", "button", ""); isError || !strings.Contains(text, "title: Welcome Taro") {
		t.Errorf("error=%v\n%s", isError, text)
	}
}
