// Command sharp-search is an MCP server with two tools: search, backed by RustXNG on loopback, and
// fetch, which reads a page as Markdown. It is a port of the Python src/server.py.
//
// Usage: sharp-search [--http] [--no-fallbacks] [--scripts] [--addr host:port] [--profile standard|full|clean]
// [--save-dir folder]
//
// --save-dir names a folder where fetch saves the whole text of a page that is longer than one answer,
// and tells the agent the path of the file. Files older than a day are deleted at start. Without it
// nothing is written to disk. Whatever the folder, the agent can also save a page wherever it chooses,
// on each call, with fetch's save_to: a full path, or a file name in that folder. A file that exists is
// never replaced.
//
// --profile picks the RustXNG providers. The default, standard, has no web search engines, only APIs
// such as Wikipedia and GitHub. full adds web search providers whose terms forbid automated use:
// read them first. Without the flag, RustXNG reads $RUSTXNG_PROFILE.
//
// It serves MCP over stdio (newline-delimited JSON-RPC), or with --http over Streamable HTTP at
// 127.0.0.1:8080/mcp. With --no-fallbacks, a blocked page isn't fetched again with other user
// agents. With --scripts, the scripts of a JavaScript bot check are run, offline, in a child
// process; it is off by default because it runs code from the page. --addr changes where --http
// listens, for example 0.0.0.0:8080 in a container.
//
// The RustXNG binary is $RUSTXNG_BIN, else rustxng next to this executable, else rustxng on PATH.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/vbassov/sharp-search-go/internal/challenge"
	"github.com/vbassov/sharp-search-go/internal/search"
	"github.com/vbassov/sharp-search-go/internal/server"
)

const usage = "Usage: sharp-search [--http] [--no-fallbacks] [--scripts] [--addr host:port] [--profile standard|full|clean] [--save-dir folder]"

func main() {
	// The binary runs itself in this hidden mode to solve a bot check under limits.
	if len(os.Args) > 1 && os.Args[1] == "__challenge" {
		os.Exit(challenge.ChildMain())
	}
	os.Exit(run(os.Args[1:]))
}

type options struct {
	http, noFallbacks, scripts bool
	addr, profile, saveDir     string
}

func parse(args []string) (options, bool) {
	o := options{addr: "127.0.0.1:8080"}
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--http":
			o.http = true
		case arg == "--no-fallbacks":
			o.noFallbacks = true
		case arg == "--scripts":
			o.scripts = true
		case arg == "--addr" && i+1 < len(args):
			i++
			o.addr = args[i]
		case strings.HasPrefix(arg, "--addr="):
			o.addr = strings.TrimPrefix(arg, "--addr=")
		case arg == "--profile" && i+1 < len(args):
			i++
			o.profile = args[i]
		case strings.HasPrefix(arg, "--profile="):
			o.profile = strings.TrimPrefix(arg, "--profile=")
		case arg == "--save-dir" && i+1 < len(args):
			i++
			o.saveDir = args[i]
			if o.saveDir == "" {
				return o, false
			}
		case strings.HasPrefix(arg, "--save-dir="):
			o.saveDir = strings.TrimPrefix(arg, "--save-dir=")
			if o.saveDir == "" {
				return o, false
			}
		default:
			return o, false
		}
	}
	switch o.profile {
	case "", "standard", "full", "clean":
	default:
		return o, false
	}
	return o, o.addr != ""
}

// unavailable is the search engine when RustXNG could not be started. The fetch tool still works.
type unavailable struct{ err error }

func (u unavailable) SearchN(context.Context, string, int) (string, error) {
	return "", fmt.Errorf("the search engine is not available: %v", u.err)
}

func run(args []string) int {
	o, ok := parse(args)
	if !ok {
		fmt.Fprintln(os.Stderr, usage)
		return 1
	}
	// Stdout is the protocol stream in stdio mode: nothing else may write to it.
	protocol := os.Stdout
	os.Stdout = os.Stderr

	var engine server.Searcher
	started, err := search.StartProfile(context.Background(), "", o.profile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sharp-search: %v\n", err)
		engine = unavailable{err}
	} else {
		engine = started
		defer started.Close()
	}

	// Containers stop with SIGTERM. The engine must not outlive this process.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
		// Reading stdin can't be interrupted: leave anyway.
		time.Sleep(2 * time.Second)
		if started != nil {
			started.Close()
		}
		os.Exit(0)
	}()

	s := server.New(engine, server.Options{Fallbacks: !o.noFallbacks, Scripts: o.scripts, SaveDir: o.saveDir})
	if o.http {
		err = server.ServeHTTP(ctx, s, o.addr, func(a net.Addr) {
			fmt.Fprintf(os.Stderr, "sharp-search-mcp: listening on http://%s/mcp\n", a)
		})
	} else {
		err = server.RunStdio(ctx, s, os.Stdin, protocol)
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "sharp-search: %v\n", err)
		return 1
	}
	return 0
}
