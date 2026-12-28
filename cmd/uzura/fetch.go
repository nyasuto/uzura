package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/network"
	"github.com/nyasuto/uzura/internal/page"
	"github.com/nyasuto/uzura/internal/semantic"
)

func runFetch() error {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	format := fs.String("format", "text", "output format: text, json, html, markdown, semantic")
	verbose := fs.Bool("verbose", false, "show page console output and token estimate (markdown only) on stderr")
	semanticDepth := fs.Int("semantic-depth", semantic.DefaultMaxDepth, "max depth for semantic tree")
	timeout := fs.Duration("timeout", network.DefaultTimeout, "request timeout")
	userAgent := fs.String("user-agent", network.DefaultUserAgent, "User-Agent header")
	obeyRobots := fs.Bool("obey-robots", false, "refuse pages, redirects and scripts that robots.txt disallows, and hosts whose robots.txt cannot be read")
	runScripts := fs.Bool("js", false, "run the scripts contained in the page")
	if err := fs.Parse(os.Args[2:]); err != nil {
		return err
	}

	if fs.NArg() == 0 {
		return fmt.Errorf("usage: uzura fetch [options] <url>")
	}
	url := fs.Arg(0)

	// Validate timeout
	if *timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}

	f := network.NewFetcher(&network.FetcherOptions{
		UserAgent:     *userAgent,
		Timeout:       *timeout,
		EnableCookies: true,
		ObeyRobots:    *obeyRobots,
	})

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	console := io.Discard
	if *verbose {
		console = os.Stderr
	}
	pg := page.New(&page.Options{
		Fetcher:       f,
		VMOptions:     []js.Option{js.WithWriter(console)},
		EnableScripts: *runScripts,
	})
	if err := pg.Navigate(ctx, url); err != nil {
		return err
	}
	if err := pg.StrandedBy(); err != nil {
		// The output is that of the page before.
		fmt.Fprintf(os.Stderr, "warning: the page's scripts %s\n", err)
	}
	doc := pg.Document()

	switch *format {
	case "text":
		printTree(os.Stdout, doc, 0)
	case "json":
		obj := nodeToMap(doc)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(obj)
	case "html":
		_, _ = fmt.Fprint(os.Stdout, dom.Serialize(doc))
	case "markdown":
		md := renderDocMarkdown(doc, pg.URL())
		_, _ = fmt.Fprint(os.Stdout, md)
		if *verbose {
			fmt.Fprintf(os.Stderr, "estimated tokens: ~%d\n", estimateTokens(md))
		}
	case "semantic":
		output := renderSemantic(doc, *semanticDepth)
		_, _ = fmt.Fprint(os.Stdout, output)
	default:
		return fmt.Errorf("unknown format: %s", *format)
	}

	return nil
}
