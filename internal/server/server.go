// Package server is the MCP server with two tools, search and fetch. It ports the protocol and tool
// code of the Python src/server.py. The search engine is internal/search and page loading is
// internal/fetch.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vbassov/sharp-search-go/internal/fetch"
	"github.com/vbassov/sharp-search-go/internal/markdown"
	"github.com/vbassov/sharp-search-go/internal/search"
)

const (
	// Name and Version are what initialize reports as serverInfo.
	Name    = "sharp-search"
	Version = "1.1.1"

	defaultLimit = search.DefaultLimit
	maxLimit     = search.MaxLimit
	// pageCharacter is the characters of a page that fetch returns at once, unless max_chars asks
	// for another number, at most maxCharacters. Claude Code keeps a tool result of up to 50,000
	// characters in the conversation and puts a longer one in a file, unless the tool says it
	// returns more: tools.go does, with the same number as maxCharacters.
	pageCharacter = 40000
	maxCharacters = 200000
	keptPages     = 16
	// concurrentCalls limits the tool calls that run at once. RustXNG idles at about 30 MB, and a fetch
	// uses up to 75 MB.
	concurrentCalls = 4
)

// Searcher is the search engine.
type Searcher interface {
	// SearchN returns the text for the agent, with at most limit results.
	SearchN(ctx context.Context, query string, limit int) (string, error)
}

// Options configures the server.
type Options struct {
	// Fallbacks retries a blocked page as the link previews of Slack and iMessage (--no-fallbacks turns
	// it off).
	Fallbacks bool
	// Scripts solves JavaScript bot checks by running a page's own scripts, offline, in a child
	// process. It is off by default (--scripts turns it on).
	Scripts bool
	// SaveDir is a folder where fetch saves the whole text of a page that it can't return at once, and
	// says its path, so that the agent can search or read the file. Empty means pages are not saved
	// (--save-dir sets it). Files older than a day are deleted when the server starts.
	SaveDir string
	// Whatever SaveDir is, the agent may ask fetch (save_to) to save a page to a path of its choice.
	// A file that exists is never replaced. See resolveSaveTo.
}

// fetchPage loads a page. Tests replace it.
var fetchPage = fetch.Fetch

// page is a fetched page kept for the next chunks.
type page struct {
	url, title string
	text       []rune
	saved      string // the file with the whole text, or empty
}

// toolError is an error message for the agent.
type toolError string

func (e toolError) Error() string { return string(e) }

type app struct {
	engine    Searcher
	fallbacks bool
	scripts   bool
	saveDir   string
	work      chan struct{}

	mu    sync.Mutex
	pages map[string]*page
	order []string // least recently used first
}

// New returns the MCP server. It has no transport yet: see RunStdio and ServeHTTP.
func New(engine Searcher, o Options) *mcp.Server {
	return newApp(engine, o).server()
}

func newApp(engine Searcher, o Options) *app {
	if o.SaveDir != "" {
		removeOldPages(o.SaveDir, savedMaxAge)
	}
	return &app{engine: engine, fallbacks: o.Fallbacks, scripts: o.Scripts, saveDir: o.SaveDir, work: make(chan struct{}, concurrentCalls), pages: map[string]*page{}}
}

func (a *app) server() *mcp.Server {
	// Nothing this server uses differs between protocol versions, and it advertises tools only: no
	// logging, no listChanged.
	s := mcp.NewServer(&mcp.Implementation{Name: Name, Version: Version}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	for _, t := range tools() {
		s.AddTool(t, a.handler(t.Name))
	}
	s.AddReceivingMiddleware(listsTheTools, unknownToolIsToolError)
	return s
}

// listsTheTools answers tools/list with toolsJSON.
func listsTheTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == "tools/list" {
			return listTools{&mcp.ListToolsResult{}}, nil
		}
		return next(ctx, method, req)
	}
}

// unknownToolIsToolError answers a call of a tool that doesn't exist as a tool error, like the
// Python does, rather than as a protocol error.
func unknownToolIsToolError(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if call, ok := req.(*mcp.CallToolRequest); ok && method == "tools/call" && call.Params != nil {
			if call.Params.Name != "search" && call.Params.Name != "fetch" {
				return errorResult("Unknown tool: " + call.Params.Name), nil
			}
		}
		return next(ctx, method, req)
	}
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func errorResult(text string) *mcp.CallToolResult {
	r := textResult(text)
	r.IsError = true
	return r
}

func (a *app) handler(name string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var arguments map[string]any
		if req.Params != nil {
			// Anything but an object counts as no arguments.
			if json.Unmarshal(req.Params.Arguments, &arguments) != nil {
				arguments = nil
			}
		}
		select {
		case a.work <- struct{}{}:
			defer func() { <-a.work }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		var text string
		var err error
		if name == "search" {
			text, err = a.search(ctx, arguments)
		} else {
			text, err = a.fetch(ctx, arguments)
		}
		if err != nil {
			var unreadable *fetch.Unreadable
			if !errors.As(err, &unreadable) && !errors.As(err, new(toolError)) {
				fmt.Fprintf(os.Stderr, "sharp-search: %s: %v\n", name, err)
			}
			message := err.Error()
			if message == "" {
				message = fmt.Sprintf("%T", err)
			}
			return errorResult(message), nil
		}
		return textResult(text), nil
	}
}

// number reads a JSON number as Python's int(value) does, or returns the default. Booleans and
// everything else that is not a number give the default.
func number(value any, fallback int) int {
	n, ok := value.(float64)
	if !ok {
		return fallback
	}
	n = math.Trunc(n)
	// Far beyond any page or result count.
	return int(math.Max(-1<<40, math.Min(1<<40, n)))
}

func stringArgument(arguments map[string]any, key string) string {
	text, _ := arguments[key].(string)
	return strings.TrimSpace(text)
}

func (a *app) search(ctx context.Context, arguments map[string]any) (string, error) {
	query := stringArgument(arguments, "query")
	if query == "" {
		return "", toolError("The query is empty")
	}
	limit := max(1, min(number(arguments["limit"], defaultLimit), maxLimit))
	text, err := a.engine.SearchN(ctx, query, limit)
	if err != nil {
		return "", toolError(err.Error())
	}
	return text, nil
}

func (a *app) fetch(ctx context.Context, arguments map[string]any) (string, error) {
	links, _ := arguments["links"].(bool)
	// A size that is not positive counts as no size.
	size := number(arguments["max_chars"], pageCharacter)
	if size <= 0 {
		size = pageCharacter
	}
	size = min(size, maxCharacters)
	return a.pageView(ctx, stringArgument(arguments, "url"), number(arguments["offset"], 0), stringArgument(arguments, "select"), links, size, stringArgument(arguments, "save_to"))
}

// pagePart returns the chunk of the page at address that starts at offset. The first chunk is always
// loaded again; the rest come from the pages kept.
func (a *app) pagePart(ctx context.Context, address string, offset int) (string, error) {
	return a.pageView(ctx, address, offset, "", false, pageCharacter, "")
}

// pageView is pagePart for the whole page, or for what matches a CSS selector, or for its links
// (those inside the matches, if there is a selector), with chunks of size characters. The chunks are
// kept per view. A saveTo asks to save the whole text of the view in that file (see resolveSaveTo).
func (a *app) pageView(ctx context.Context, address string, offset int, selector string, links bool, size int, saveTo string) (string, error) {
	key := address
	if selector != "" || links {
		key = fmt.Sprintf("%s\x00select=%s\x00links=%v", address, selector, links)
	}
	var p *page
	if offset > 0 {
		a.mu.Lock()
		p = a.pages[key]
		a.mu.Unlock()
	}
	if p == nil {
		loaded, err := fetchPage(ctx, address, fetch.Options{Fallbacks: a.fallbacks, Scripts: a.scripts})
		if err != nil {
			return "", err
		}
		text := loaded.Text
		if selector != "" || links {
			if text, err = view(loaded, selector, links); err != nil {
				return "", toolError(err.Error())
			}
		}
		p = &page{url: loaded.URL, title: loaded.Title, text: []rune(text)}
		if a.saveDir != "" && saveTo == "" && len(p.text) > size {
			saved, err := savePage(a.saveDir, key, address, p)
			if err != nil {
				// The page is still returned, in chunks.
				fmt.Fprintf(os.Stderr, "sharp-search: could not save the page: %v\n", err)
			}
			p.saved = saved
		}
		a.keep(key, p)
	}
	// A save the agent asked for. If it fails the page is still returned, with the reason.
	named, note := "", ""
	if saveTo != "" {
		var err error
		if named, err = a.saveAs(saveTo, p); err != nil {
			note = fmt.Sprintf("\n[Not saved: %v]", err)
		}
	}
	start := min(max(0, offset), len(p.text))
	end := min(len(p.text), start+size)
	part := string(p.text[start:end])
	if part == "" {
		if start > 0 {
			part = "(offset is past the end of the page)"
		} else {
			part = "(the page has no text)"
		}
	}
	if start == 0 {
		head := ""
		if p.title != "" {
			head = "# " + p.title + "\n"
		}
		part = head + p.url + "\n\n" + part
	}
	if end < len(p.text) {
		part += fmt.Sprintf("\n\n[Characters %d-%d of %d. Use offset=%d to continue]", start, end, len(p.text), end)
		if p.saved != "" && named == "" {
			part += fmt.Sprintf("\n[The whole text is saved in %s]", p.saved)
		}
	}
	if named != "" {
		part += fmt.Sprintf("\n\n[The whole text is saved in %s]", named)
	}
	part += note
	return part, nil
}

// view is the text of a loaded page reduced to a selector, or to its links.
func view(p fetch.Page, selector string, links bool) (string, error) {
	if len(p.HTML) == 0 {
		return "", errors.New("select and links need an HTML page, and this one is not")
	}
	if links {
		found, err := markdown.Links(p.HTML, p.URL, p.Charset, selector)
		if err != nil {
			return "", err
		}
		if len(found) == 0 {
			return "(no links found)", nil
		}
		return markdown.FormatLinks(found), nil
	}
	text, matched, err := markdown.Select(p.HTML, p.URL, p.Charset, selector)
	if err != nil {
		return "", err
	}
	if matched == 0 {
		return fmt.Sprintf("(no element matches %q)", selector), nil
	}
	return text, nil
}

// keep remembers the page, and forgets the ones stored longest ago beyond keptPages.
func (a *app) keep(address string, p *page) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.pages[address]; ok {
		for i, key := range a.order {
			if key == address {
				a.order = append(a.order[:i], a.order[i+1:]...)
				break
			}
		}
	}
	a.pages[address] = p
	a.order = append(a.order, address)
	for len(a.order) > keptPages {
		delete(a.pages, a.order[0])
		a.order = a.order[1:]
	}
}
