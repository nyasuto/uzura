package main

import (
	"fmt"
	"os"

	"github.com/nyasuto/uzura/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: uzura <command> [options]")
		fmt.Fprintln(os.Stderr, "commands: parse, fetch, serve, mcp, wpt, version")
		os.Exit(1)
	}

	switch os.Args[1] {
	case "version", "--version":
		fmt.Println("uzura", version.Current())
	case "parse":
		if err := runParse(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "fetch":
		if err := runFetch(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "serve":
		if err := runServe(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "mcp":
		if err := runMCP(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "wpt":
		if err := runWPT(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		os.Exit(1)
	}
}
