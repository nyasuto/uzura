package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/page"
)

// A click after which a timer tries to go to the local network has worked, but
// the caller has to learn why the page is still the same. This is not a subprocess
// test, because there no server can pass for one on the internet.
func TestInteractTellsAboutBlockedNavigation(t *testing.T) {
	lan := httptest.NewServer(http.NotFoundHandler())
	defer lan.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<p>hello</p><b onclick="setTimeout(function() { location.href='%s/' }, 5)">x</b><i onclick="document.title='y'">y</i>`, lan.URL)
	}))
	defer public.Close()

	p := page.New(&page.Options{EnableScripts: true, Fetcher: network.NewFetcher(&network.FetcherOptions{
		IsPrivate: func(ap netip.AddrPort) bool { return "http://"+ap.String() == lan.URL },
	})})
	defer p.Close()
	if err := p.Navigate(context.Background(), public.URL); err != nil {
		t.Fatal(err)
	}
	session := NewPageSession()
	session.pages["p_test"] = &heldPage{page: p, id: "p_test"}

	click := func(selector string) string {
		t.Helper()
		args, _ := json.Marshal(InteractParams{PageRef: PageRef{PageID: "p_test"}, Selector: selector, Action: "click"})
		result, err := handleInteract(session, args)
		if err != nil || result.IsError {
			t.Fatalf("click %s: %+v, %v", selector, result, err)
		}
		return result.Content[0].Text
	}
	if got, want := click("b"), "clicked\nnot followed: the page's scripts tried to go on to "+lan.URL+"/: "; !strings.HasPrefix(got, want) {
		t.Errorf("blocked: %q, want %q...", got, want)
	}
	if got := click("i"); got != "clicked" {
		t.Errorf("the next click still tells about the previous one: %q", got)
	}
}
