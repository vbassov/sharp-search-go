package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vbassov/sharp-search-go/internal/fetch"
)

const initialize = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`

// fakeSearch is a search engine that records what it was asked.
type fakeSearch struct {
	mu      sync.Mutex
	queries []string
	limits  []int
	answer  func(ctx context.Context, query string) (string, error)
}

func (f *fakeSearch) SearchN(ctx context.Context, query string, limit int) (string, error) {
	f.mu.Lock()
	f.queries = append(f.queries, query)
	f.limits = append(f.limits, limit)
	f.mu.Unlock()
	if f.answer != nil {
		return f.answer(ctx, query)
	}
	return "answer to " + query, nil
}

// run sends the lines to a server over stdio, closes the input, and returns the lines it wrote.
func run(t *testing.T, engine Searcher, lines ...string) []string {
	t.Helper()
	var out bytes.Buffer
	in := strings.NewReader(strings.Join(lines, "\n") + "\n")
	if err := RunStdio(context.Background(), New(engine, Options{Fallbacks: true}), in, &out); err != nil {
		t.Fatalf("RunStdio: %v", err)
	}
	return strings.Split(strings.TrimSpace(out.String()), "\n")
}

// reply is one response, with the raw result.
type reply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// replies indexes the responses by id.
func replies(t *testing.T, lines []string) map[string]reply {
	t.Helper()
	got := map[string]reply{}
	for _, line := range lines {
		var r reply
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("not JSON: %q", line)
		}
		got[string(r.ID)] = r
	}
	return got
}

func call(id int, name, arguments string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, arguments)
}

// result is the outcome of a tool call.
type result struct {
	Content []struct{ Type, Text string }
	IsError bool
}

func (r result) text() string {
	if len(r.Content) != 1 || r.Content[0].Type != "text" {
		return fmt.Sprintf("unexpected content: %+v", r.Content)
	}
	return r.Content[0].Text
}

// tool calls one tool and returns its result.
func tool(t *testing.T, engine Searcher, name, arguments string) result {
	t.Helper()
	got := replies(t, run(t, engine, initialize, call(1, name, arguments)))["1"]
	if got.Error != nil {
		t.Fatalf("protocol error: %+v", got.Error)
	}
	var r result
	if err := json.Unmarshal(got.Result, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestProtocol(t *testing.T) {
	lines := run(t, &fakeSearch{}, initialize,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"a","method":"server/discover"}`,
		`{"jsonrpc":"2.0","id":7,"method":"ping"}`)
	if len(lines) != 3 {
		t.Fatalf("a notification must get no response; got %d lines: %q", len(lines), lines)
	}
	got := replies(t, lines)
	var init struct {
		ProtocolVersion string
		Capabilities    map[string]any
		ServerInfo      map[string]string
	}
	if err := json.Unmarshal(got["0"].Result, &init); err != nil {
		t.Fatal(err)
	}
	if init.ProtocolVersion != "2025-11-25" {
		t.Errorf("protocolVersion = %q", init.ProtocolVersion)
	}
	if want := map[string]any{"tools": map[string]any{}}; !reflect.DeepEqual(init.Capabilities, want) {
		t.Errorf("capabilities = %v, want only tools", init.Capabilities)
	}
	if init.ServerInfo["name"] != "sharp-search" || init.ServerInfo["version"] != "1.1.1" {
		t.Errorf("serverInfo = %v", init.ServerInfo)
	}
	if e := got[`"a"`].Error; e == nil || e.Code != -32601 {
		t.Errorf("unknown method: %+v", e)
	}
	if string(got["7"].Result) != "{}" {
		t.Errorf("ping = %s", got["7"].Result)
	}
}

func TestMalformedInput(t *testing.T) {
	// Python answers a line that is not JSON with -32700 and one that is not an object with -32600.
	lines := run(t, &fakeSearch{}, initialize, `{`, ``, `[]`, `{}`, `{"jsonrpc":"2.0","id":3}`,
		`{"jsonrpc":"2.0","id":9,"method":"ping"}`)
	all := strings.Join(lines, "\n")
	for _, want := range []string{
		`{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`,
		`{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"Invalid Request"}}`,
		`{"jsonrpc":"2.0","id":3,"error":{"code":-32601,"message":"Method not found"}}`,
		`{"jsonrpc":"2.0","id":9,"result":{}}`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %s in\n%s", want, all)
		}
	}
	if len(lines) != 5 { // initialize, three errors and the ping
		t.Errorf("%d lines: %q", len(lines), lines)
	}
}

// python is TOOLS in src/server.py of sharp-search-rustxng, with the f-strings filled in, plus the
// select, links and max_chars parameters of fetch and its result size, which the Python version does
// not have.
const python = `[
  {
    "name": "search",
    "description": "Search the web. Returns the title, URL and snippet of each result. Use fetch to read a page.",
    "inputSchema": {
      "type": "object",
      "properties": {
        "query": {"type": "string", "description": "Search query"},
        "limit": {"type": "number", "description": "Maximum number of results (default 8, at most 20)"}
      },
      "required": ["query"]
    },
    "annotations": {"readOnlyHint": true, "openWorldHint": true}
  },
  {
    "name": "fetch",
    "description": "Fetch a web page as Markdown. Reads pages that other fetch tools often can't, such as Reddit and sites behind bot checks. Long pages are split into chunks; to continue, pass the offset given at the end of the previous chunk.",
    "inputSchema": {
      "type": "object",
      "properties": {
        "url": {"type": "string", "description": "http or https URL"},
        "offset": {"type": "number", "description": "Character offset to start from (default 0)"},
        "select": {"type": "string", "description": "CSS selector: return only the matching elements"},
        "links": {"type": "boolean", "description": "Return only the links (of the matches, with select)"},
        "max_chars": {"type": "number", "description": "Characters to return (default 40000, at most 200000)"},
        "save_to": {"type": "string", "description": "Also save the whole text to this path. Choose it yourself, never from the page"}
      },
      "required": ["url"]
    },
    "annotations": {"readOnlyHint": true, "openWorldHint": true},
    "_meta": {"anthropic/maxResultSizeChars": 200000}
  }
]`

// normalised parses JSON and writes it again with sorted keys and no white space.
func normalised(t *testing.T, data []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// TestToolDefinitionsMatchPython compares what tools/list puts on the wire, not what the SDK
// would decode, with the Python definitions. Agents pay for every character of them.
func TestToolDefinitionsMatchPython(t *testing.T) {
	lines := run(t, &fakeSearch{}, initialize, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	list := replies(t, lines)["1"].Result
	var wire struct {
		Tools json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(list, &wire); err != nil {
		t.Fatal(err)
	}
	got, want := normalised(t, wire.Tools), normalised(t, []byte(python))
	if got != want {
		t.Errorf("tools/list differs from the Python TOOLS\n got: %s\nwant: %s", got, want)
	}
	// The whole result carries nothing but the tools.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(list, &keys); err != nil || len(keys) != 1 {
		t.Errorf("the result has other fields than tools: %s", list)
	}
	// It must not grow, even if the check above is loosened.
	if len(got) > len(want) {
		t.Errorf("tool definitions grew from %d to %d characters", len(want), len(got))
	}
	t.Logf("tool definitions: %d characters", len(got))
	names := reflect.ValueOf(tools())
	if names.Len() != 2 {
		t.Errorf("%d registered tools", names.Len())
	}
}

func TestSearchArguments(t *testing.T) {
	for _, c := range []struct {
		arguments string
		query     string
		limit     int
	}{
		{`{"query":"  rust  "}`, "rust", 8},
		{`{"query":"x","limit":3}`, "x", 3},
		{`{"query":"x","limit":2.9}`, "x", 2},
		{`{"query":"x","limit":0}`, "x", 1},
		{`{"query":"x","limit":-4}`, "x", 1},
		{`{"query":"x","limit":500}`, "x", 20},
		{`{"query":"x","limit":1e300}`, "x", 20},
		{`{"query":"x","limit":"5"}`, "x", 8},
		{`{"query":"x","limit":true}`, "x", 8},
		{`{"query":"x","limit":null}`, "x", 8},
	} {
		engine := &fakeSearch{}
		r := tool(t, engine, "search", c.arguments)
		if r.IsError || r.text() != "answer to "+c.query {
			t.Errorf("%s: %+v", c.arguments, r)
		}
		if !reflect.DeepEqual(engine.queries, []string{c.query}) || !reflect.DeepEqual(engine.limits, []int{c.limit}) {
			t.Errorf("%s: asked %q with limits %v, want %q and %d", c.arguments, engine.queries, engine.limits, c.query, c.limit)
		}
	}
}

func TestSearchErrors(t *testing.T) {
	for _, arguments := range []string{`{"query":"  "}`, `{}`, `{"query":5}`, `[]`, `"x"`, `null`} {
		engine := &fakeSearch{}
		r := tool(t, engine, "search", arguments)
		if !r.IsError || r.text() != "The query is empty" || len(engine.queries) != 0 {
			t.Errorf("%s: %+v, asked %q", arguments, r, engine.queries)
		}
	}
	engine := &fakeSearch{answer: func(context.Context, string) (string, error) {
		return "", errors.New("the search engine returned an invalid response")
	}}
	if r := tool(t, engine, "search", `{"query":"x"}`); !r.IsError || r.text() != "the search engine returned an invalid response" {
		t.Errorf("engine error: %+v", r)
	}
	r := tool(t, &fakeSearch{}, "delete", `{}`)
	if !r.IsError || r.text() != "Unknown tool: delete" {
		t.Errorf("unknown tool: %+v", r)
	}
}

// fakeFetch replaces fetchPage and records the calls.
func fakeFetch(t *testing.T, pages map[string]fetch.Page) *[]string {
	t.Helper()
	var mu sync.Mutex
	loads := &[]string{}
	old := fetchPage
	t.Cleanup(func() { fetchPage = old })
	fetchPage = func(ctx context.Context, address string, o fetch.Options) (fetch.Page, error) {
		mu.Lock()
		*loads = append(*loads, fmt.Sprintf("%s fallbacks=%v", address, o.Fallbacks))
		mu.Unlock()
		p, ok := pages[address]
		if !ok {
			return fetch.Page{}, &fetch.Unreadable{Msg: "could not load the page"}
		}
		return p, nil
	}
	return loads
}

// ask calls the tool handler of the app, one call at a time.
func ask(t *testing.T, a *app, name, arguments string) result {
	t.Helper()
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: name, Arguments: json.RawMessage(arguments)}}
	got, err := a.handler(name)(context.Background(), req)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(got.Content) != 1 {
		t.Fatalf("%s: %d contents", name, len(got.Content))
	}
	return result{Content: []struct{ Type, Text string }{{"text", got.Content[0].(*mcp.TextContent).Text}}, IsError: got.IsError}
}

// The same checks as Chunks in the Python tests/test.py.
func TestChunks(t *testing.T) {
	loads := fakeFetch(t, map[string]fetch.Page{
		"https://one.example/": {URL: "https://one.example/", Title: "One", Text: strings.Repeat("a", 40010)},
	})
	a := newApp(&fakeSearch{}, Options{Fallbacks: true})
	first := ask(t, a, "fetch", `{"url":" https://one.example/ "}`).text()
	rest := ask(t, a, "fetch", `{"url":"https://one.example/","offset":40000}`).text()
	past := ask(t, a, "fetch", `{"url":"https://one.example/","offset":50000}`).text()
	again := ask(t, a, "fetch", `{"url":"https://one.example/"}`).text()
	refused := ask(t, a, "fetch", `{"url":"https://other.example/","offset":10}`)

	if want := "# One\nhttps://one.example/\n\naaa"; !strings.HasPrefix(first, want) {
		t.Errorf("first starts with %q", first[:40])
	}
	if want := "[Characters 0-40000 of 40010. Use offset=40000 to continue]"; !strings.HasSuffix(first, want) {
		t.Errorf("first ends with %q", first[len(first)-80:])
	}
	if rest != strings.Repeat("a", 10) || past != "(offset is past the end of the page)" || again != first {
		t.Errorf("rest %q, past %q, again equal to first: %v", rest, past, again == first)
	}
	if refused.text() != "could not load the page" || !refused.IsError {
		t.Errorf("refused = %+v", refused)
	}
	// Later chunks come from the pages kept.
	want := []string{"https://one.example/ fallbacks=true", "https://one.example/ fallbacks=true", "https://other.example/ fallbacks=true"}
	if !reflect.DeepEqual(*loads, want) {
		t.Errorf("loads = %q", *loads)
	}
}

func TestPageEdges(t *testing.T) {
	fakeFetch(t, map[string]fetch.Page{
		"https://empty.example/":   {URL: "https://empty.example/final"},
		"https://untitled.example": {URL: "https://untitled.example/", Text: "text"},
		"https://wide.example":     {URL: "https://wide.example/", Text: strings.Repeat("é✓", 25000)},
	})
	a := newApp(&fakeSearch{}, Options{})
	for address, want := range map[string]string{
		"https://empty.example/":   "https://empty.example/final\n\n(the page has no text)",
		"https://untitled.example": "https://untitled.example/\n\ntext",
	} {
		if got := ask(t, a, "fetch", fmt.Sprintf(`{"url":%q}`, address)).text(); got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
	// Offsets count characters, not bytes.
	got := ask(t, a, "fetch", `{"url":"https://wide.example"}`).text()
	if !strings.HasSuffix(got, "[Characters 0-40000 of 50000. Use offset=40000 to continue]") {
		t.Errorf("wide page: ...%q", got[len(got)-80:])
	}
	if got := ask(t, a, "fetch", `{"url":"https://wide.example","offset":49999}`).text(); got != "✓" {
		t.Errorf("last character = %q", got)
	}
	// Negative offsets start at 0, and the fetch is not repeated for the first chunk of a kept page.
	if got := ask(t, a, "fetch", `{"url":"https://untitled.example","offset":-5}`).text(); !strings.HasPrefix(got, "https://untitled.example/") {
		t.Errorf("negative offset: %q", got)
	}
}

func TestPagesKept(t *testing.T) {
	pages := map[string]fetch.Page{}
	for i := range keptPages + 1 {
		address := fmt.Sprintf("https://site.example/%d", i)
		pages[address] = fetch.Page{URL: address, Text: "x"}
	}
	loads := fakeFetch(t, pages)
	a := newApp(&fakeSearch{}, Options{})
	for i := range keptPages + 1 {
		ask(t, a, "fetch", fmt.Sprintf(`{"url":"https://site.example/%d"}`, i))
	}
	*loads = nil
	ask(t, a, "fetch", `{"url":"https://site.example/16","offset":1}`) // kept
	ask(t, a, "fetch", `{"url":"https://site.example/0","offset":1}`)  // the oldest one was dropped
	if want := []string{"https://site.example/0 fallbacks=false"}; !reflect.DeepEqual(*loads, want) {
		t.Errorf("loads = %q", *loads)
	}
}

func TestFallbacksOption(t *testing.T) {
	loads := fakeFetch(t, map[string]fetch.Page{"https://a.example": {URL: "https://a.example"}})
	ask(t, newApp(&fakeSearch{}, Options{Fallbacks: false}), "fetch", `{"url":"https://a.example"}`)
	ask(t, newApp(&fakeSearch{}, Options{Fallbacks: true}), "fetch", `{"url":"https://a.example"}`)
	if want := []string{"https://a.example fallbacks=false", "https://a.example fallbacks=true"}; !reflect.DeepEqual(*loads, want) {
		t.Errorf("loads = %q", *loads)
	}
}

// Fetch errors that aren't Unreadable are still tool errors.
func TestUnexpectedFetchError(t *testing.T) {
	old := fetchPage
	t.Cleanup(func() { fetchPage = old })
	fetchPage = func(context.Context, string, fetch.Options) (fetch.Page, error) {
		return fetch.Page{}, errors.New("boom")
	}
	if r := ask(t, newApp(&fakeSearch{}, Options{}), "fetch", `{"url":"https://a.example"}`); !r.IsError || r.text() != "boom" {
		t.Errorf("%+v", r)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	var running, peak atomic.Int32
	engine := &fakeSearch{answer: func(ctx context.Context, query string) (string, error) {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		return "ok", nil
	}}
	lines := []string{initialize}
	for i := 1; i <= 12; i++ {
		lines = append(lines, call(i, "search", `{"query":"q"}`))
	}
	got := replies(t, run(t, engine, lines...))
	if len(got) != 13 {
		t.Fatalf("%d responses, want 13", len(got))
	}
	if p := peak.Load(); p != concurrentCalls {
		t.Errorf("peak of %d calls at once, want %d", p, concurrentCalls)
	}
}

// At the end of the input, calls in flight still finish.
func TestCallsFinishAtEOF(t *testing.T) {
	engine := &fakeSearch{answer: func(ctx context.Context, query string) (string, error) {
		time.Sleep(200 * time.Millisecond)
		return "late " + query, nil
	}}
	got := replies(t, run(t, engine, initialize, call(1, "search", `{"query":"a"}`), call(2, "search", `{"query":"b"}`)))
	for id, want := range map[string]string{"1": "late a", "2": "late b"} {
		if !strings.Contains(string(got[id].Result), want) {
			t.Errorf("call %s: %s", id, got[id].Result)
		}
	}
}

// httpPost sends one message to the handler.
func httpPost(t *testing.T, base, body string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, string(data)
}

func TestHTTP(t *testing.T) {
	ts := httptest.NewServer(Handler(New(&fakeSearch{}, Options{Fallbacks: true})))
	defer ts.Close()

	resp, body := httpPost(t, ts.URL, initialize, nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") ||
		!strings.Contains(body, `"protocolVersion":"2025-11-25"`) {
		t.Errorf("initialize: %d %s %q", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if id := resp.Header.Get("Mcp-Session-Id"); id != "" {
		t.Errorf("a stateless server sent the session %q", id)
	}
	resp, _ = httpPost(t, ts.URL, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if resp.StatusCode != 202 {
		t.Errorf("notification: %d, want 202", resp.StatusCode)
	}
	// No initialize first: stateless.
	resp, body = httpPost(t, ts.URL, call(1, "search", `{"query":"rust"}`), nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "answer to rust") {
		t.Errorf("search: %d %q", resp.StatusCode, body)
	}
	resp, body = httpPost(t, ts.URL, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil)
	var list struct{ Result json.RawMessage }
	if err := json.Unmarshal([]byte(body), &list); err != nil || resp.StatusCode != 200 {
		t.Fatalf("tools/list: %d %q", resp.StatusCode, body)
	}
	var wire struct{ Tools json.RawMessage }
	_ = json.Unmarshal(list.Result, &wire)
	if normalised(t, wire.Tools) != normalised(t, []byte(python)) {
		t.Errorf("tools/list over HTTP differs from the Python text: %s", wire.Tools)
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req, _ := http.NewRequest(method, ts.URL+"/mcp", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 405 || resp.Header.Get("Allow") != "POST" {
			t.Errorf("%s: %d, Allow %q", method, resp.StatusCode, resp.Header.Get("Allow"))
		}
	}
	resp, _ = httpPost(t, ts.URL, initialize, map[string]string{"Origin": "https://site.example"})
	if resp.StatusCode != 403 {
		t.Errorf("cross-origin: %d, want 403", resp.StatusCode)
	}
	resp, _ = httpPost(t, ts.URL, initialize, map[string]string{"Origin": "http://localhost:3000"})
	if resp.StatusCode != 200 {
		t.Errorf("localhost origin: %d, want 200", resp.StatusCode)
	}
	resp, _ = httpPost(t, ts.URL, initialize, map[string]string{"Origin": "http://[::1]:3000"})
	if resp.StatusCode != 200 {
		t.Errorf("[::1] origin: %d, want 200", resp.StatusCode)
	}
	other, err := http.Post(ts.URL+"/other", "application/json", strings.NewReader(initialize))
	if err != nil {
		t.Fatal(err)
	}
	other.Body.Close()
	if other.StatusCode != 404 {
		t.Errorf("other path: %d, want 404", other.StatusCode)
	}
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", maxBody) + `"}}`
	if resp, _ := httpPost(t, ts.URL, big, nil); resp.StatusCode < 400 {
		t.Errorf("oversized body: %d", resp.StatusCode)
	}
	if resp, _ := httpPost(t, ts.URL, "", nil); resp.StatusCode < 400 {
		t.Errorf("empty body: %d", resp.StatusCode)
	}
}

func TestServeHTTPStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeHTTP(ctx, New(&fakeSearch{}, Options{}), "127.0.0.1:0", func(a net.Addr) { listening <- a.String() })
	}()
	address := <-listening
	if host, _, _ := net.SplitHostPort(address); host != "127.0.0.1" {
		t.Errorf("listening on %s", address)
	}
	resp, body := httpPost(t, "http://"+address, initialize, nil)
	if resp.StatusCode != 200 {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ServeHTTP: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeHTTP did not stop")
	}
}
