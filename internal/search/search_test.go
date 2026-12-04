package search

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func text(t *testing.T, body string, limit int) string {
	t.Helper()
	got, err := Format([]byte(body), limit)
	if err != nil {
		t.Fatalf("Format(%s): %v", body, err)
	}
	return got
}

// The same checks as Search in the Python tests/test.py.
func TestFormat(t *testing.T) {
	body := `{
		"answers": ["42", {"answer": "forty-two", "url": "https://a.example"}, 7, {"answer": 7}],
		"infoboxes": [{"infobox": "Rust", "content": "A  language\nfor systems."}, {"infobox": "Empty"}, "text"],
		"results": [{"title": " First ", "url": "https://one.example", "content": "One\n  two"}, {"title": "No address"},
			{"url": "https://three.example"}, {"title": "Fourth", "url": "https://four.example"}, 5, {"url": 5}],
		"unresponsive_engines": [["duckduckgo", "CAPTCHA"]]
	}`
	want := "42\n\nforty-two\n\nRust: A language for systems.\n\n" +
		"1. First\n   https://one.example\n   One two\n\n2. https://three.example\n   https://three.example"
	if got := text(t, body, 2); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if got := text(t, body, 0); strings.Contains(got, "1. ") {
		t.Errorf("limit 0 gave results: %q", got)
	}
	if got := text(t, body, 3); !strings.Contains(got, "3. Fourth\n   https://four.example") {
		t.Errorf("limit 3: %q", got)
	}
}

func TestFormatInfoboxWithoutTitle(t *testing.T) {
	if got := text(t, `{"results":[],"infoboxes":[{"content":" text "}]}`, 8); got != "text" {
		t.Errorf("got %q", got)
	}
}

func TestSnippetsAreTruncated(t *testing.T) {
	got := text(t, `{"results":[{"url":"https://x.example","content":"`+strings.Repeat("a", 900)+`"}]}`, 8)
	want := "1. https://x.example\n   https://x.example\n   " + strings.Repeat("a", 500) + "…"
	if got != want {
		t.Errorf("got %q", got)
	}
	// Characters, not bytes.
	got = text(t, `{"results":[{"url":"https://x.example","title":"`+strings.Repeat("é", 501)+`"}]}`, 8)
	if !strings.HasPrefix(got, "1. "+strings.Repeat("é", 500)+"…\n") {
		t.Errorf("multibyte title: %q", got)
	}
	// Exactly the limit is kept whole.
	got = text(t, `{"results":[{"url":"https://x.example","title":"`+strings.Repeat("b", 500)+`"}]}`, 8)
	if strings.Contains(got, "…") {
		t.Errorf("a title of 500 characters was cut: %q", got)
	}
}

func TestWhitespaceIsCollapsed(t *testing.T) {
	got := text(t, `{"results":[{"url":"https://x.example","title":"a \tb c\u001dd\r\n"}]}`, 8)
	if !strings.HasPrefix(got, "1. a b c d\n") {
		t.Errorf("got %q", got)
	}
}

func TestNothingFound(t *testing.T) {
	if got := text(t, `{"results":[],"unresponsive_engines":[["duckduckgo","CAPTCHA"],["google","timeout"],[],"x",["bing",null,3]]}`, 8); got !=
		"No results found. Engines that failed: duckduckgo: CAPTCHA; google: timeout; bing: None: 3" {
		t.Errorf("got %q", got)
	}
	if got := text(t, `{"results":[]}`, 8); got != "No results found" {
		t.Errorf("got %q", got)
	}
	// Results without a usable address count as no results.
	if got := text(t, `{"results":[{"title":"x"}]}`, 8); got != "No results found" {
		t.Errorf("got %q", got)
	}
}

func TestInvalidAnswer(t *testing.T) {
	for _, body := range []string{"<html>403</html>", "", "[]", `{"results":{}}`, `{}`, `{"results":[]} x`, "null"} {
		if _, err := Format([]byte(body), 8); err == nil || err.Error() != "the search engine returned an invalid response" {
			t.Errorf("Format(%q) error = %v", body, err)
		}
	}
}

// engineAt returns an Engine that talks to a fake engine instead of a child process.
func engineAt(t *testing.T, handler http.Handler) (*Engine, *httptest.Server) {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	e := &Engine{
		client: &http.Client{
			Timeout:       requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		child: &child{port: port, done: make(chan struct{})},
	}
	return e, ts
}

func TestQueryEncoding(t *testing.T) {
	var got string
	e, _ := engineAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RequestURI()
		w.Write([]byte(`{"results":[]}`))
	}))
	if _, err := e.Search(context.Background(), "c++ & rust?"); err != nil {
		t.Fatal(err)
	}
	if want := "/search?q=c%2B%2B+%26+rust%3F&format=json"; got != want {
		t.Errorf("asked %q, want %q", got, want)
	}
}

func TestSearchFormatsAnswer(t *testing.T) {
	e, _ := engineAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"results":[{"url":"https://a.example","title":"A"},{"url":"https://b.example","title":"B"}]}`))
	}))
	got, err := e.SearchN(context.Background(), "x", 1)
	if err != nil || got != "1. A\n   https://a.example" {
		t.Errorf("got %q, %v", got, err)
	}
	got, err = e.Search(context.Background(), "x")
	if err != nil || !strings.Contains(got, "2. B") {
		t.Errorf("got %q, %v", got, err)
	}
}

// The engine answers "!!" queries with a redirect. Following it would load that page from here.
func TestRedirectsAreNotFollowed(t *testing.T) {
	var followed sync.WaitGroup
	followed.Add(1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Done()
	}))
	defer target.Close()
	for _, status := range []int{301, 302, 303, 307, 308} {
		e, _ := engineAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, status)
		}))
		_, err := e.Search(context.Background(), "!! rust")
		if err == nil || err.Error() != `"!!" shortcuts are not supported. Remove "!!" from the query` {
			t.Errorf("status %d: error = %v", status, err)
		}
	}
	done := make(chan struct{})
	go func() { followed.Wait(); close(done) }()
	select {
	case <-done:
		t.Error("the redirect was followed")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestHTTPErrors(t *testing.T) {
	e, _ := engineAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusForbidden)
	}))
	if _, err := e.Search(context.Background(), "x"); err == nil || err.Error() != "the search engine failed: HTTP 403" {
		t.Errorf("error = %v", err)
	}
	e, _ = engineAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>"))
	}))
	if _, err := e.Search(context.Background(), "x"); err == nil || err.Error() != "the search engine returned an invalid response" {
		t.Errorf("error = %v", err)
	}
}

func TestEngineNotResponding(t *testing.T) {
	e, ts := engineAt(t, http.NotFoundHandler())
	ts.Close()
	// The child is gone too, so it isn't worth waiting for the port.
	close(e.child.done)
	e.bin = "does-not-exist-anywhere"
	if _, err := e.Search(context.Background(), "x"); err == nil || err.Error() != "the search engine is not responding" {
		t.Errorf("error = %v", err)
	}
}

func TestResolve(t *testing.T) {
	t.Setenv("RUSTXNG_BIN", "")
	if got, err := resolve("given"); err != nil || got != "given" {
		t.Errorf("resolve(given) = %q, %v", got, err)
	}
	t.Setenv("RUSTXNG_BIN", "from-env")
	if got, err := resolve(""); err != nil || got != "from-env" {
		t.Errorf("resolve() = %q, %v", got, err)
	}
	t.Setenv("RUSTXNG_BIN", "")
	t.Setenv("PATH", "")
	if _, err := resolve(""); err == nil {
		t.Error("resolve found a binary without any")
	}
}

func TestStartFailsClearly(t *testing.T) {
	if _, err := Start(context.Background(), "does-not-exist-anywhere"); err == nil || !strings.Contains(err.Error(), "could not start") {
		t.Errorf("error = %v", err)
	}
}

func TestWaitForPort(t *testing.T) {
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	// A child that has exited ends the wait at once.
	gone := &child{port: port, done: make(chan struct{})}
	close(gone.done)
	started := time.Now()
	if err := waitForPort(context.Background(), gone, 30*time.Second); err == nil || time.Since(started) > 5*time.Second {
		t.Errorf("exited child: %v after %v", err, time.Since(started))
	}
	// A child that never listens times out.
	silent := &child{port: port, done: make(chan struct{})}
	if err := waitForPort(context.Background(), silent, 200*time.Millisecond); err == nil {
		t.Error("waited for a port that never opened")
	}
	// A port that opens late is found.
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	if err := waitForPort(context.Background(), silent, 5*time.Second); err != nil {
		t.Errorf("open port: %v", err)
	}
}

// TestRealEngine runs the real binary: RUSTXNG_BIN=path go test ./internal/search/
func TestRealEngine(t *testing.T) {
	bin := os.Getenv("RUSTXNG_BIN")
	if bin == "" {
		t.Skip("RUSTXNG_BIN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	e, err := Start(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	child := e.child
	pid := child.cmd.Process.Pid
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(child.port))
	if conn, err := net.Dial("tcp", address); err != nil {
		t.Fatalf("the engine does not listen on %s: %v", address, err)
	} else {
		conn.Close()
	}
	t.Logf("rustxng pid %d on %s", pid, address)

	got, err := e.Search(ctx, "golang")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	t.Logf("search answer: %.300q", got)
	if got == "" {
		t.Error("empty answer")
	}
	if _, err := e.Search(ctx, "!!w golang"); err == nil || !strings.Contains(err.Error(), "shortcuts are not supported") {
		t.Errorf("!! query: %v", err)
	}

	e.Close()
	select {
	case <-child.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the child is still running after Close")
	}
	if _, err := net.DialTimeout("tcp", address, time.Second); err == nil {
		t.Error("the port is still open after Close")
	}
	if _, err := e.Search(ctx, "x"); err == nil {
		t.Error("Search works after Close")
	}
	e.Close() // twice is fine
}
