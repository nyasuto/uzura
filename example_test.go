package uzura_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"

	"github.com/nyasuto/uzura"
)

// serve starts a site for an example. It runs until the tests end.
func serve(handler http.HandlerFunc) *httptest.Server { return httptest.NewServer(handler) }

// Log in with a form, and read what comes after it.
func Example() {
	site := serve(func(w http.ResponseWriter, r *http.Request) {
		if name := r.FormValue("user"); name != "" {
			fmt.Fprintf(w, "<h1>Welcome, %s</h1>", name)
			return
		}
		fmt.Fprint(w, `<form method="post"><input name="user"><button>Log in</button></form>`)
	})

	ctx := context.Background()
	p, err := uzura.New().Open(ctx, site.URL)
	if err != nil {
		log.Fatal(err)
	}
	user, err := p.Find("input[name=user]")
	if err != nil {
		log.Fatal(err)
	}
	if _, err := user.Fill(ctx, "taro"); err != nil {
		log.Fatal(err)
	}
	if _, err := user.Submit(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Println(p.Text())
	// Output: Welcome, taro
}

// Let a language model choose what to do: it reads the semantic tree and answers
// with a number.
func ExamplePage_SemanticTree() {
	site := serve(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<nav><a href="/news">News</a> <a href="/help">Help</a></nav>`)
	})

	p, err := uzura.New().Open(context.Background(), site.URL)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(p.SemanticTree(0))

	link, err := p.Find("node:3")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(link.Text())
	// Output:
	// [navigation] News Help
	//   [link#2] News → /news
	//   [link#3] Help → /help
	// Help
}
