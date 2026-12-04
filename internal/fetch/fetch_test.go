package fetch

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vbassov/sharp-search-go/internal/challenge"
)

// MARK: Fakes

var (
	titleTag   = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	droppedTag = regexp.MustCompile(`(?s)<title>.*?</title>|<script[^>]*>.*?</script>|<nav>.*?</nav>`)
	anyTag     = regexp.MustCompile(`<[^>]*>`)
	spaces     = regexp.MustCompile(`\s+`)
	pageLink   = regexp.MustCompile(`<a href="[^#"]`)
)

// fakePageText stands in for markdown.PageText: the text outside tags, without titles, scripts and menus.
func fakePageText(body []byte, base, charset string) (string, string) {
	title := ""
	if m := titleTag.FindSubmatch(body); m != nil {
		title = string(m[1])
	}
	text := anyTag.ReplaceAllString(droppedTag.ReplaceAllString(string(body), " "), " ")
	return title, strings.TrimSpace(spaces.ReplaceAllString(text, " "))
}

func fakeLinkCount(body []byte) int { return len(pageLink.FindAll(body, -1)) }

func fakeCharsetOf(contentType string, body []byte) string { return "utf-8" }

// setup replaces the other packages and the hooks for one test, and restores them after it.
func setup(t *testing.T) {
	t.Helper()
	saved := struct {
		pageText     func([]byte, string, string) (string, string)
		linkCount    func([]byte) int
		charsetOf    func(string, []byte) string
		challengeRun func(context.Context, string, string) (*challenge.Step, error)
		lookupIP     func(context.Context, string) ([]net.IPAddr, error)
		hosts        map[string]netip.Addr
		roots        *x509.CertPool
		agents       []string
		timeout      time.Duration
	}{pageText, linkCount, charsetOf, challengeRun, lookupIP, testHosts, testRoots, agents, fetchTimeout}
	t.Cleanup(func() {
		pageText, linkCount, charsetOf, challengeRun, lookupIP = saved.pageText, saved.linkCount, saved.charsetOf, saved.challengeRun, saved.lookupIP
		testHosts, testRoots, agents, fetchTimeout = saved.hosts, saved.roots, saved.agents, saved.timeout
	})
	pageText, linkCount, charsetOf = fakePageText, fakeLinkCount, fakeCharsetOf
	challengeRun = func(context.Context, string, string) (*challenge.Step, error) { return nil, nil }
	testHosts = map[string]netip.Addr{"site.test": netip.MustParseAddr("127.0.0.1"), "example.com": netip.MustParseAddr("127.0.0.1")}
}

// MARK: Site

const botCheck = `<form method="GET" action="/checked"><input type="hidden" name="solution"></form><script>solve()</script>`

// site is a local stand-in for a public website, after the Python tests' Site.
type site struct {
	mu     sync.Mutex
	hits   map[string]int
	agents []string
	protos []string
	bodies []string
}

func (s *site) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	agent := r.UserAgent()
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.hits[r.URL.Path]++
	s.agents = append(s.agents, agent)
	s.protos = append(s.protos, r.Proto)
	s.bodies = append(s.bodies, r.Method+" "+r.Header.Get("Content-Type")+" "+string(body))
	s.mu.Unlock()
	answer := func(status int, kind, body string) {
		w.Header().Set("Content-Type", kind)
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
	cookie, _ := r.Cookie("passed")
	passed := cookie != nil && cookie.Value == "1"
	switch r.URL.Path {
	case "/hop":
		http.Redirect(w, r, "/page", http.StatusFound)
	case "/loop":
		http.Redirect(w, r, "/loop", http.StatusFound)
	case "/away":
		w.Header().Set("Location", r.URL.Query().Get("to"))
		w.WriteHeader(http.StatusFound)
	case "/see-other":
		http.Redirect(w, r, "/method", http.StatusSeeOther)
	case "/method":
		answer(200, "text/plain", r.Method)
	case "/page":
		answer(200, "text/html", "<title>Arrived</title><p>Arrived</p>")
	case "/checked":
		if r.URL.Query().Get("solution") == "abab" && passed {
			answer(200, "text/html", "<p>Welcome</p>")
		} else {
			answer(200, "text/html", botCheck)
		}
	case "/posted":
		if r.Method == "POST" && string(body) == "solution=abab" && passed {
			answer(200, "text/html", "<p>Welcome</p>")
		} else {
			answer(200, "text/html", botCheck)
		}
	case "/shell":
		if strings.HasPrefix(agent, "Slackbot") {
			answer(200, "text/html", "<p>Welcome to the page</p>")
		} else {
			answer(200, "text/html", "<nav>"+strings.Repeat(`<a href="/page">Page</a>`, 10)+"</nav><p>Loading...</p><script></script>")
		}
	case "/splash":
		if strings.HasPrefix(agent, "Slackbot") {
			answer(200, "text/html", "<p>Welcome to the page</p>")
		} else {
			answer(200, "text/html", "<p>Checking</p><script></script>")
		}
	case "/anubis":
		if strings.Contains(agent, "Mozilla") {
			answer(200, "text/html", `<script id="anubis_version">"v1"</script><p>Making sure you're not a bot!</p>`)
		} else {
			answer(200, "text/html", "<p>Welcome</p>")
		}
	case "/previews", "/limited":
		status := 403
		if r.URL.Path == "/limited" {
			status = 429
		}
		if strings.HasPrefix(agent, "Slackbot") {
			status = 200
		}
		answer(status, "text/html", "<p>Welcome</p>")
	case "/refused":
		if strings.Contains(agent, "Safari") {
			answer(403, "text/html", "")
		} else {
			answer(200, "text/html", "")
		}
	case "/picture":
		answer(200, "image/png", "\x89PNG")
	case "/json":
		answer(200, "application/json; charset=utf-8", `{"a": 1}`)
	case "/big":
		answer(200, "text/plain", strings.Repeat("a", maxBytes+1<<20))
	case "/drip":
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(200)
		for {
			if _, err := io.WriteString(w, "<p>Drop</p>"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	default:
		answer(404, "text/html", "<p>Not here</p>")
	}
}

// serve starts the site over plain HTTP and returns it with its base URL at site.test.
func serve(t *testing.T) (*site, string) {
	t.Helper()
	s := &site{hits: map[string]int{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	return s, "http://site.test:" + port(t, server)
}

func port(t *testing.T, server *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

func fetch(t *testing.T, address string, fallbacks bool) (Page, error) {
	t.Helper()
	page, err := Fetch(context.Background(), address, Options{Fallbacks: fallbacks, Scripts: true})
	if err != nil {
		var u *Unreadable
		if !errors.As(err, &u) {
			t.Fatalf("error %v is %T, not *Unreadable", err, err)
		}
		if _, ok := err.(*Unreadable); !ok {
			t.Fatalf("error %v is %T, not *Unreadable", err, err)
		}
	}
	return page, err
}

func wantError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want one containing %q", err, want)
	}
}

// MARK: Addresses

func TestPublic(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"93.184.215.14", true},
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"2606:4700:4700::1111", true},
		{"::ffff:8.8.8.8", true},
		{"64:ff9b::808:808", true},
		{"192.0.0.9", true},
		{"2001:4:112::1", true},
		{"127.0.0.1", false},
		{"127.255.255.254", false},
		{"10.0.0.1", false},
		{"172.17.0.1", false},
		{"172.31.255.255", false},
		{"192.168.1.1", false},
		{"169.254.169.254", false},
		{"100.64.0.1", false},
		{"100.127.255.255", false},
		{"224.0.0.1", false},
		{"239.255.255.250", false},
		{"0.0.0.0", false},
		{"0.1.2.3", false},
		{"255.255.255.255", false},
		{"240.0.0.1", false},
		{"192.0.0.1", false},
		{"192.0.2.1", false},
		{"198.18.0.1", false},
		{"198.51.100.1", false},
		{"203.0.113.1", false},
		{"::", false},
		{"::1", false},
		{"::ffff:127.0.0.1", false},
		{"::ffff:10.0.0.1", false},
		{"::ffff:169.254.169.254", false},
		{"::127.0.0.1", false},
		{"64:ff9b::7f00:1", false},
		{"64:ff9b::a9fe:a9fe", false},
		{"64:ff9b::a00:1", false},
		{"64:ff9b:1::808:808", false},
		{"fe80::1", false},
		{"fe80::1%eth0", false},
		{"fec0::1", false},
		{"fc00::1", false},
		{"fd12:3456::1", false},
		{"ff02::1", false},
		{"ff0e::1", false},
		{"2001:db8::1", false},
		{"2001::1", false},
		{"2002:7f00:1::1", false},
		{"100::1", false},
	}
	for _, c := range cases {
		if got := public(netip.MustParseAddr(c.ip)); got != c.want {
			t.Errorf("public(%s) = %v, want %v", c.ip, got, c.want)
		}
	}
	if public(netip.Addr{}) {
		t.Error("the zero address is public")
	}
}

func TestRejectsNonPublicAddresses(t *testing.T) {
	for _, address := range []string{
		"http://127.0.0.1/", "http://localhost:8080/", "http://10.0.0.1/", "http://172.17.0.1/", "http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/", "http://100.64.0.1/", "http://224.0.0.1/", "http://0.0.0.0/",
		"http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://[fe80::1]/", "http://[fe80::1%25eth0]/",
		"http://[64:ff9b::7f00:1]/", "http://[64:ff9b::a9fe:a9fe]/",
	} {
		t.Run(address, func(t *testing.T) {
			_, err := fetch(t, address, true)
			wantError(t, err, "is not a public address")
		})
	}
}

func TestRejectsNonHTTPURLs(t *testing.T) {
	for _, address := range []string{
		"file:///etc/passwd", "ftp://example.com/", "example.com", "http:///path", "http://example.com:99999/",
		"http://example.com:0/", "", "javascript:alert(1)", "http://[::1/",
	} {
		t.Run(address, func(t *testing.T) {
			_, err := fetch(t, address, true)
			wantError(t, err, "not an http(s) URL")
		})
	}
}

func TestPin(t *testing.T) {
	setup(t)
	answers := map[string][]string{
		"v6first.test":       {"2606:4700:4700::1111", "93.184.215.14"},
		"v6only.test":        {"2606:4700:4700::1111"},
		"private.test":       {"2606:4700:4700::1111", "10.0.0.1"},
		"mapped.test":        {"::ffff:127.0.0.1"},
		"rebind.test":        {"93.184.215.14", "127.0.0.1"},
		"empty.test":         {},
		"Mixed.TEST":         {"93.184.215.14"},
		"xn--bcher-kva.test": {"93.184.215.14"},
	}
	lookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		found, ok := answers[host]
		if !ok {
			return nil, errors.New("no such host")
		}
		var out []net.IPAddr
		for _, a := range found {
			out = append(out, net.IPAddr{IP: net.ParseIP(a)})
		}
		return out, nil
	}
	cases := []struct {
		address, ip, err string
	}{
		{"https://v6first.test/", "93.184.215.14", ""},
		{"https://v6only.test/", "2606:4700:4700::1111", ""},
		{"https://rebind.test/", "93.184.215.14", ""},
		{"https://Mixed.TEST/", "93.184.215.14", ""},
		{"https://bücher.test/", "93.184.215.14", ""},
		{"https://private.test/", "", "private.test is not a public address"},
		{"https://mapped.test/", "", "mapped.test is not a public address"},
		{"https://empty.test/", "", "could not resolve empty.test"},
		{"https://missing.test/", "", "could not resolve missing.test"},
	}
	for _, c := range cases {
		_, got, err := pin(context.Background(), c.address)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("pin(%s) error = %v, want %q", c.address, err, c.err)
			}
			continue
		}
		if err != nil || got.ip.String() != c.ip {
			t.Errorf("pin(%s) = %v, %v; want %s", c.address, got.ip, err, c.ip)
		}
	}
	_, got, _ := pin(context.Background(), "http://v6first.test:8080/")
	if got.port != 8080 || got.host != "v6first.test" {
		t.Errorf("pin kept %s:%d", got.host, got.port)
	}
}

func TestDialerOnlyReachesThePinnedAddress(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	p := listener.Addr().(*net.TCPAddr).Port
	dial := pinnedDial(target{host: "site.test", port: p, ip: netip.MustParseAddr("127.0.0.1")})
	ps := strconv.Itoa(p)
	for _, c := range []struct {
		network, addr string
		ok            bool
	}{
		{"tcp", "site.test:" + ps, true},
		{"tcp4", "SITE.test:" + ps, true},
		{"tcp", "other.test:" + ps, false},
		{"tcp", "127.0.0.1:" + ps, false},
		{"tcp", "site.test:1", false},
		{"tcp", "site.test", false},
		{"udp", "site.test:" + ps, false},
	} {
		conn, err := dial(context.Background(), c.network, c.addr)
		if conn != nil {
			conn.Close()
		}
		if (err == nil) != c.ok {
			t.Errorf("dial(%s, %s) error = %v, want ok=%v", c.network, c.addr, err, c.ok)
		}
	}
}

// MARK: Fetching

func TestPage(t *testing.T) {
	setup(t)
	s, base := serve(t)
	page, err := fetch(t, base+"/page", true)
	if err != nil || page.URL != base+"/page" || page.Title != "Arrived" || page.Text != "Arrived" || !strings.Contains(string(page.HTML), "Arrived") {
		t.Fatalf("got %+v, %v", page, err)
	}
	if !strings.Contains(s.agents[0], "Safari/605.1.15") {
		t.Errorf("user agent %q is not Safari's", s.agents[0])
	}
	page, err = fetch(t, base+"/json", true)
	if err != nil || page.Text != `{"a": 1}` || page.Title != "" {
		t.Errorf("JSON page = %+v, %v", page, err)
	}
}

func TestTLSKeepsTheNameAndDialsThePinnedIP(t *testing.T) {
	setup(t)
	s := &site{hits: map[string]int{}}
	server := httptest.NewUnstartedServer(s)
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	testRoots = x509.NewCertPool()
	testRoots.AddCert(server.Certificate())
	// The certificate is for example.com, so the handshake only passes if the SNI is the URL's host.
	base := "https://example.com:" + port(t, server)
	page, err := fetch(t, base+"/page", true)
	if err != nil || page.Text != "Arrived" {
		t.Fatalf("got %+v, %v", page, err)
	}
	if s.protos[0] != "HTTP/2.0" {
		t.Errorf("Safari session spoke %s, want HTTP/2.0", s.protos[0])
	}
	page, err = fetch(t, base+"/previews", true)
	if err != nil || page.Text != "Welcome" {
		t.Fatalf("fallback over TLS got %+v, %v", page, err)
	}
}

func TestRedirects(t *testing.T) {
	setup(t)
	s, base := serve(t)
	page, err := fetch(t, base+"/hop", true)
	if err != nil || page.URL != base+"/page" || page.Text != "Arrived" {
		t.Errorf("hop: got %+v, %v", page, err)
	}
	p := strings.TrimPrefix(base, "http://site.test:")
	for _, c := range []struct{ to, err string }{
		{"http://127.0.0.1:" + p + "/page", "127.0.0.1 is not a public address"},
		{"http://127.0.0.2:" + p + "/page", "127.0.0.2 is not a public address"},
		{"http://169.254.169.254/latest/meta-data/", "169.254.169.254 is not a public address"},
		{"http://[::1]:" + p + "/page", "::1 is not a public address"},
		{"http://[::ffff:7f00:1]:" + p + "/page", "is not a public address"},
		{"http://localhost:" + p + "/page", "localhost is not a public address"},
		{"http://10.0.0.1/", "10.0.0.1 is not a public address"},
		{"file:///etc/passwd", "not an http(s) URL: file:///etc/passwd"},
	} {
		t.Run(c.to, func(t *testing.T) {
			before := s.count("/page")
			_, err := fetch(t, base+"/away?to="+url.QueryEscape(c.to), true)
			wantError(t, err, c.err)
			if s.count("/page") != before {
				t.Error("the refused target was reached")
			}
		})
	}
}

func TestRedirectLimit(t *testing.T) {
	setup(t)
	s, base := serve(t)
	_, err := fetch(t, base+"/loop", true)
	if err == nil || err.Error() != "could not load the page: too many redirects" {
		t.Fatalf("error = %v", err)
	}
	if got := s.count("/loop"); got != maxRedirects+1 {
		t.Errorf("sent %d requests, want %d", got, maxRedirects+1)
	}
}

func TestScriptsAreOffByDefault(t *testing.T) {
	setup(t)
	_, base := serve(t)
	ran := false
	challengeRun = func(context.Context, string, string) (*challenge.Step, error) { ran = true; return nil, nil }
	if _, err := Fetch(context.Background(), base+"/checked", Options{Fallbacks: true}); err != nil {
		t.Fatal(err)
	}
	if ran {
		t.Error("the page's scripts ran without Options.Scripts")
	}
	if _, err := Fetch(context.Background(), base+"/checked", Options{Fallbacks: true, Scripts: true}); err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Error("the page's scripts did not run with Options.Scripts")
	}
}

func TestSeeOtherTurnsPostIntoGet(t *testing.T) {
	setup(t)
	_, base := serve(t)
	challengeRun = func(_ context.Context, address, _ string) (*challenge.Step, error) {
		return &challenge.Step{Method: "POST", URL: strings.Replace(address, "/checked", "/see-other", 1), Body: "a=1", Type: "application/x-www-form-urlencoded"}, nil
	}
	page, err := fetch(t, base+"/checked", true)
	if err != nil || page.Text != "GET" || page.URL != base+"/checked" {
		t.Errorf("got %+v, %v", page, err)
	}
}

func TestBodyIsCapped(t *testing.T) {
	setup(t)
	_, base := serve(t)
	page, err := fetch(t, base+"/big", true)
	if err != nil || len(page.Text) != maxBytes {
		t.Fatalf("got %d bytes, %v; want %d", len(page.Text), err, maxBytes)
	}
}

func TestUnreadable(t *testing.T) {
	setup(t)
	_, base := serve(t)
	for _, c := range []struct{ path, err string }{
		{"/missing", "could not load the page: HTTP 404"},
		{"/picture", "not a text page: image/png"},
	} {
		_, err := fetch(t, base+c.path, true)
		if err == nil || err.Error() != c.err {
			t.Errorf("%s: error = %v, want %q", c.path, err, c.err)
		}
	}
	// Nothing listens on site.test's port 1.
	_, err := fetch(t, "http://site.test:1/", true)
	wantError(t, err, "could not load the page: ")
}

func TestBotCheckIsSolved(t *testing.T) {
	setup(t)
	s, base := serve(t)
	var seen []string
	challengeRun = func(_ context.Context, address, html string) (*challenge.Step, error) {
		seen = append(seen, address)
		if !strings.Contains(html, "solve()") {
			t.Errorf("challenge got %q", html)
		}
		return &challenge.Step{Method: "GET", URL: address + "?solution=abab", Cookie: " passed=1; other=x"}, nil
	}
	page, err := fetch(t, base+"/checked", true)
	if err != nil || page.URL != base+"/checked" || page.Title != "" || page.Text != "Welcome" {
		t.Fatalf("got %+v, %v", page, err)
	}
	if len(seen) != 1 || s.count("/checked") != 2 {
		t.Errorf("ran the challenge %d times and loaded the page %d times", len(seen), s.count("/checked"))
	}

	// A POST with a body, as a form would send it.
	challengeRun = func(_ context.Context, address, _ string) (*challenge.Step, error) {
		return &challenge.Step{Method: "post", URL: address, Body: "solution=abab", Type: "application/x-www-form-urlencoded", Cookie: "passed=1"}, nil
	}
	page, err = fetch(t, base+"/posted", true)
	if err != nil || page.Text != "Welcome" {
		t.Fatalf("POST: got %+v, %v", page, err)
	}
	if last := s.bodies[len(s.bodies)-1]; last != "POST application/x-www-form-urlencoded solution=abab" {
		t.Errorf("POST sent %q", last)
	}
}

func TestBotCheckRounds(t *testing.T) {
	setup(t)
	s, base := serve(t)
	runs := 0
	challengeRun = func(_ context.Context, address, _ string) (*challenge.Step, error) {
		runs++
		return &challenge.Step{Method: "GET", URL: address}, nil
	}
	page, err := fetch(t, base+"/checked", false)
	if err != nil || page.Text != "" || page.URL != base+"/checked" {
		t.Fatalf("got %+v, %v", page, err)
	}
	if runs != rounds || s.count("/checked") != rounds+1 {
		t.Errorf("ran %d challenges and %d loads, want %d and %d", runs, s.count("/checked"), rounds, rounds+1)
	}
}

func TestBotCheckStepsAreRefused(t *testing.T) {
	setup(t)
	s, base := serve(t)
	p := strings.TrimPrefix(base, "http://site.test:")
	for _, step := range []*challenge.Step{
		{Method: "GET", URL: "http://example.com:" + p + "/page"},
		{Method: "GET", URL: "http://127.0.0.1:" + p + "/page"},
		{Method: "GET", URL: "/page"},
		{Method: "GET", URL: "javascript:void(0)"},
		{Method: "DELETE", URL: base + "/page"},
		{Method: "", URL: base + "/page"},
	} {
		challengeRun = func(context.Context, string, string) (*challenge.Step, error) { return step, nil }
		page, err := fetch(t, base+"/checked", false)
		if err != nil || page.Text != "" {
			t.Errorf("step %+v: got %+v, %v", step, page, err)
		}
	}
	challengeRun = func(context.Context, string, string) (*challenge.Step, error) { return nil, errors.New("crashed") }
	if page, err := fetch(t, base+"/checked", false); err != nil || page.Text != "" {
		t.Errorf("failed run: got %+v, %v", page, err)
	}
	if s.count("/page") != 0 {
		t.Error("a refused step was followed")
	}
}

func TestShortPageWithLinksIsNotABotCheck(t *testing.T) {
	setup(t)
	s, base := serve(t)
	page, err := fetch(t, base+"/shell", true)
	if err != nil || page.Text != "Loading..." {
		t.Fatalf("got %+v, %v", page, err)
	}
	if len(s.agents) != 1 {
		t.Errorf("sent %d requests, want 1", len(s.agents))
	}
}

func TestSparsePage(t *testing.T) {
	setup(t)
	_, base := serve(t)
	ran := false
	challengeRun = func(context.Context, string, string) (*challenge.Step, error) { ran = true; return nil, nil }
	for _, c := range []struct {
		name      string
		agents    []string
		fallbacks bool
		want      string
	}{
		{"retried as link previews", agents, true, "Welcome to the page"},
		{"no agents", nil, true, "Checking"},
		{"fallbacks off", agents, false, "Checking"},
	} {
		t.Run(c.name, func(t *testing.T) {
			saved := agents
			agents = c.agents
			defer func() { agents = saved }()
			page, err := fetch(t, base+"/splash", c.fallbacks)
			if err != nil || page.Text != c.want {
				t.Errorf("got %+v, %v; want %q", page, err, c.want)
			}
		})
	}
	if ran {
		t.Error("a page with text went to the challenge")
	}
}

func TestBlockedFetchRetriesAsLinkPreviews(t *testing.T) {
	setup(t)
	s, base := serve(t)
	for _, path := range []string{"/anubis", "/previews", "/limited"} {
		t.Run(path, func(t *testing.T) {
			page, err := fetch(t, base+path, true)
			if err != nil || page.Text != "Welcome" || page.URL != base+path {
				t.Errorf("got %+v, %v", page, err)
			}
		})
	}
	if !strings.HasPrefix(s.agents[len(s.agents)-1], "Slackbot") {
		t.Errorf("last agent %q", s.agents[len(s.agents)-1])
	}
	_, err := fetch(t, base+"/refused", true)
	if err == nil || err.Error() != "could not load the page: HTTP 403" {
		t.Errorf("refused: error = %v", err)
	}

	saved := agents
	agents = nil
	_, err = fetch(t, base+"/anubis", true)
	agents = saved
	if err == nil || err.Error() != "could not load the page: blocked by a bot check" {
		t.Errorf("anubis without agents: error = %v", err)
	}
}

func TestFallbacksCanBeTurnedOff(t *testing.T) {
	setup(t)
	s, base := serve(t)
	page, err := fetch(t, base+"/anubis", false)
	if err != nil || page.Text != "Making sure you're not a bot!" {
		t.Errorf("anubis: got %+v, %v", page, err)
	}
	for path, status := range map[string]int{"/previews": 403, "/limited": 429} {
		_, err = fetch(t, base+path, false)
		if want := fmt.Sprintf("could not load the page: HTTP %d", status); err == nil || err.Error() != want {
			t.Errorf("%s: error = %v, want %q", path, err, want)
		}
	}
	for _, agent := range s.agents {
		if !strings.Contains(agent, "Safari/605.1.15") || strings.Contains(agent, "Twitterbot") {
			t.Errorf("fallback agent %q was used", agent)
		}
	}
}

func TestSlowPageTimesOut(t *testing.T) {
	setup(t)
	_, base := serve(t)
	fetchTimeout = 500 * time.Millisecond
	start := time.Now()
	_, err := fetch(t, base+"/drip", true)
	if err == nil || err.Error() != "could not load the page: timed out" {
		t.Fatalf("error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %s", elapsed)
	}
}

func TestDeadlineCoversTheFallbacks(t *testing.T) {
	setup(t)
	_, base := serve(t)
	fetchTimeout = 500 * time.Millisecond
	var calls atomic.Int32
	// The bot check eats the whole deadline, so the fallbacks have none left.
	challengeRun = func(ctx context.Context, _, _ string) (*challenge.Step, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	start := time.Now()
	page, err := fetch(t, base+"/checked", true)
	if err != nil || page.Text != "" {
		t.Fatalf("got %+v, %v", page, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second || calls.Load() != 1 {
		t.Errorf("took %s and %d challenges", elapsed, calls.Load())
	}
}

func TestDecode(t *testing.T) {
	for _, c := range []struct {
		body    []byte
		charset string
		want    string
	}{
		{[]byte("caf\xc3\xa9"), "utf-8", "café"},
		{[]byte("caf\xe9"), "windows-1252", "café"},
		{[]byte("caf\xe9"), "", "caf�"},
		{[]byte("a\xff\xfeb"), "no-such-charset", "a��b"},
	} {
		if got := decode(c.body, c.charset); got != c.want {
			t.Errorf("decode(%q, %q) = %q, want %q", c.body, c.charset, got, c.want)
		}
	}
}
