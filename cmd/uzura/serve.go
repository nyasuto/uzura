package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strconv"

	"github.com/nyasuto/uzura/internal/cdp"
)

func runServe() error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fs.String("host", "127.0.0.1", "address to listen on; the server has no authentication")
	port := fs.Int("port", 9222, "CDP server port")
	runScripts := fs.Bool("js", false, "run the scripts contained in pages")
	if err := fs.Parse(os.Args[2:]); err != nil {
		return err
	}

	addr := net.JoinHostPort(*host, strconv.Itoa(*port))
	s := cdp.NewServer(
		cdp.WithAddr(addr),
		cdp.WithBrowserVersion(fmt.Sprintf("Uzura/%s", Version)),
	)
	cdp.Setup(s, cdp.SetupOptions{EnableScripts: *runScripts})

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	if err := s.Start(ctx); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "CDP server listening on %s\n", s.Addr())
	if bound, err := netip.ParseAddrPort(s.Addr()); err == nil && !bound.Addr().IsLoopback() {
		fmt.Fprintln(os.Stderr, "WARNING: the CDP server has no authentication; anyone who can reach this address can control it")
	}
	fmt.Fprintf(os.Stderr, "DevTools WebSocket: ws://%s/devtools/page/default\n", s.Addr())

	<-ctx.Done()
	return s.Shutdown(context.Background())
}
