// Package fetch loads a web page with a Safari TLS and HTTP/2 fingerprint and returns it as Markdown.
// It is a port of the Python src/fetch.py.
//
// Only public IPs are reached: the host and every redirect target are resolved and checked here, and
// each connection is dialed to the checked IP, never to a second lookup. A page with scripts but no
// text is treated as a JavaScript bot check: internal/challenge runs its scripts offline, and the
// fetch follows the navigation they trigger.
package fetch

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	fhttp "github.com/bogdanfinn/fhttp"
	fcookiejar "github.com/bogdanfinn/fhttp/cookiejar"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
	utls "github.com/bogdanfinn/utls"
	"golang.org/x/net/html/charset"
	"golang.org/x/net/idna"

	"github.com/vbassov/sharp-search-go/internal/challenge"
	"github.com/vbassov/sharp-search-go/internal/markdown"
)

// Page is the result of a fetch.
type Page struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Text  string `json:"text"`

	// HTML and Charset are the page as received, for reading part of it (markdown.Select and Links).
	// They are empty for a page that is not HTML.
	HTML    []byte `json:"-"`
	Charset string `json:"-"`
}

// Unreadable is an error message meant for the agent, when a page can't be read.
type Unreadable struct{ Msg string }

func (e *Unreadable) Error() string { return e.Msg }

// Options configures Fetch.
type Options struct {
	// Fallbacks retries a blocked page as the link previews of Slack and iMessage.
	Fallbacks bool
	// Scripts solves JavaScript bot checks by running a page's own scripts, offline, in a child
	// process (internal/challenge). It is off by default: it runs code from the page.
	Scripts bool
}

type noScriptsKey struct{}

const (
	maxBytes     = 6 << 20
	maxRedirects = 5
	// rounds is how many bot checks one fetch solves.
	rounds = 2
	// A page with scripts, less text and fewer links than this may be a bot check that answers like
	// a page. Short pages and JavaScript apps look the same.
	sparseText  = 1000
	sparseLinks = 10
)

// fetchTimeout bounds a whole fetch, fallbacks included, not each request. Tests shorten it.
var fetchTimeout = 30 * time.Second

// The packages this one uses, as variables so that tests can replace them.
var (
	pageText     = markdown.PageText
	linkCount    = markdown.LinkCount
	charsetOf    = markdown.CharsetOf
	challengeRun = challenge.Run
	lookupIP     = net.DefaultResolver.LookupIPAddr
)

// Test hooks. Both stay nil outside this package's tests, and nothing outside the package can set them.
var (
	// testHosts maps host names to the address they resolve to, which is then reached even if it is
	// not public. It lets tests use httptest servers on loopback; IP literals and other names are
	// still resolved and checked.
	testHosts map[string]netip.Addr
	// testRoots replaces the system roots, to trust an httptest TLS server.
	testRoots *x509.CertPool
)

// Fetch loads address. Errors from the page itself are *Unreadable.
func Fetch(ctx context.Context, address string, o Options) (Page, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	if !o.Scripts {
		ctx = context.WithValue(ctx, noScriptsKey{}, true)
	}
	var page *Page
	var refusal *Unreadable
	first, sparse, err := fetchIn(ctx, newSafariSession(), address, o.Fallbacks)
	if err != nil {
		var b *blocked
		if !errors.As(err, &b) {
			return Page{}, err
		}
		refusal = b.Unreadable
	} else {
		if !(o.Fallbacks && sparse) {
			return first, nil
		}
		page = &first
	}
	shortest := 0
	if page != nil {
		shortest = utf8.RuneCountInString(page.Text)
	}
	for _, agent := range agents {
		other, _, err := fetchIn(ctx, newPlainSession(agent), address, o.Fallbacks)
		if err != nil {
			continue
		}
		// Some sites answer the agents they don't serve with an empty page.
		if utf8.RuneCountInString(other.Text) > shortest {
			return other, nil
		}
	}
	if page != nil {
		return *page, nil
	}
	return Page{}, refusal
}

// fetchIn returns the page, and whether it may be a bot check that answers like a page.
func fetchIn(ctx context.Context, s session, address string, fallbacks bool) (Page, bool, error) {
	r := request{method: "GET", address: address}
	shown := ""
	var got loaded
	var title, text string
	var scripted bool
	for sentOn := 0; sentOn <= rounds; sentOn++ {
		var err error
		if got, err = load(ctx, s, r, fallbacks); err != nil {
			return Page{}, false, err
		}
		if (got.kind != "text/html" && got.kind != "application/xhtml+xml") || len(bytes.Trim(got.body, asciiSpace)) == 0 {
			return Page{URL: or(shown, got.url), Text: decode(got.body, got.charset)}, false, nil
		}
		title, text = pageText(got.body, got.url, got.charset)
		scripted = bytes.Contains(bytes.ToLower(got.body), []byte("<script"))
		if text != "" || sentOn == rounds || !scripted {
			break
		}
		next := challengeStep(ctx, s, got.url, decode(got.body, got.charset))
		if next == nil {
			break
		}
		r = *next
		// Report the requested URL, not the bot check's.
		shown = or(shown, got.url)
	}
	sparse := scripted && utf8.RuneCountInString(text) < sparseText && linkCount(got.body) < sparseLinks
	return Page{URL: or(shown, got.url), Title: title, Text: text, HTML: got.body, Charset: got.charset}, sparse, nil
}

// challengeStep runs the page's scripts and returns the request they make, or nil if there is none
// or it leaves the site. The cookies the scripts set go into the session.
func challengeStep(ctx context.Context, s session, address, html string) *request {
	if ctx.Value(noScriptsKey{}) != nil {
		return nil
	}
	step, err := challengeRun(ctx, address, html)
	if err != nil || step == nil || step.URL == "" || step.Method == "" {
		return nil
	}
	site, err := url.Parse(address)
	if err != nil {
		return nil
	}
	target, err := url.Parse(step.URL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host != site.Host || target.User.String() != site.User.String() {
		return nil
	}
	method := strings.ToUpper(step.Method)
	if method != "GET" && method != "POST" {
		return nil
	}
	for _, pair := range strings.Split(step.Cookie, ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(pair), "=")
		if name != "" {
			s.setCookie(site, name, value)
		}
	}
	return &request{method: method, address: step.URL, body: step.Body, contentType: step.Type}
}

// MARK: Loading

type request struct {
	method, address   string
	body, contentType string
}

type loaded struct {
	url, kind, charset string
	body               []byte
}

const asciiSpace = " \t\n\r\v\f"

// load sends r and follows its redirects. They are followed here, not by the client, so that each
// target is resolved and checked.
func load(ctx context.Context, s session, r request, fallbacks bool) (loaded, error) {
	var resp *response
	for hop := 0; ; hop++ {
		if hop > maxRedirects {
			return loaded{}, &Unreadable{Msg: "could not load the page: too many redirects"}
		}
		u, t, err := pin(ctx, r.address)
		if err != nil {
			return loaded{}, err
		}
		if resp, err = s.do(ctx, t, r); err != nil {
			return loaded{}, loadError(ctx, err)
		}
		location := resp.header.Get("Location")
		if !isRedirect(resp.status) || location == "" {
			break
		}
		resp.body.Close()
		next, err := u.Parse(location)
		if err != nil {
			return loaded{}, &Unreadable{Msg: "not an http(s) URL: " + location}
		}
		r.address = next.String()
		if resp.status == 303 || (r.method == "POST" && (resp.status == 301 || resp.status == 302)) {
			r = request{method: "GET", address: r.address}
		}
	}
	defer resp.body.Close()
	if err := checkBlocked(fallbacks, resp.status, nil); err != nil {
		return loaded{}, err
	}
	if resp.status >= 400 {
		return loaded{}, &Unreadable{Msg: fmt.Sprintf("could not load the page: HTTP %d", resp.status)}
	}
	contentType := "text/html"
	if values := resp.header.Values("Content-Type"); len(values) > 0 {
		contentType = values[0]
	}
	kind, _, _ := strings.Cut(contentType, ";")
	kind = strings.ToLower(strings.TrimSpace(kind))
	if !(strings.HasPrefix(kind, "text/") || strings.HasSuffix(kind, "json") || strings.HasSuffix(kind, "xml") || strings.HasSuffix(kind, "javascript")) {
		return loaded{}, &Unreadable{Msg: "not a text page: " + kind}
	}
	body, err := io.ReadAll(io.LimitReader(resp.body, maxBytes))
	if err != nil {
		return loaded{}, loadError(ctx, err)
	}
	if err := checkBlocked(fallbacks, resp.status, body); err != nil {
		return loaded{}, err
	}
	return loaded{url: r.address, kind: kind, charset: charsetOf(contentType, body), body: body}, nil
}

func isRedirect(status int) bool {
	switch status {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}

func loadError(ctx context.Context, err error) *Unreadable {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &Unreadable{Msg: "could not load the page: timed out"}
	case ctx.Err() != nil:
		return &Unreadable{Msg: "could not load the page: canceled"}
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return &Unreadable{Msg: "could not load the page: timed out"}
	}
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	return &Unreadable{Msg: "could not load the page: " + err.Error()}
}

// MARK: Addresses

// target is a checked address that one request may connect to.
type target struct {
	host string // the URL's host, as the transports pass it to the dialer
	port int
	ip   netip.Addr
}

// pin parses address, resolves its host and checks that the address is public.
func pin(ctx context.Context, address string) (*url.URL, target, error) {
	notURL := &Unreadable{Msg: "not an http(s) URL: " + address}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, target{}, notURL
	}
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if p := u.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil || port < 1 || port > 65535 {
			return nil, target{}, notURL
		}
	}
	host := u.Hostname()
	name := strings.ToLower(host)
	ip, allowed, err := resolve(ctx, host)
	if err != nil {
		return nil, target{}, &Unreadable{Msg: "could not resolve " + name}
	}
	if !allowed && !public(ip) {
		return nil, target{}, &Unreadable{Msg: name + " is not a public address"}
	}
	return u, target{host: host, port: port, ip: ip.WithZone("").Unmap()}, nil
}

// resolve returns the address to connect to for host: its first IPv4 address, since containers
// often have no IPv6 route, or else its first one. allowed is true for the test hosts.
func resolve(ctx context.Context, host string) (ip netip.Addr, allowed bool, err error) {
	if ip, ok := testHosts[strings.ToLower(host)]; ok {
		return ip, true, nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip, false, nil
	}
	// The transports dial an internationalized host by its punycode form; so does the lookup.
	if !isASCII(host) {
		if host, err = idna.Lookup.ToASCII(host); err != nil {
			return netip.Addr{}, false, err
		}
	}
	found, err := lookupIP(ctx, host)
	if err != nil {
		return netip.Addr{}, false, err
	}
	var first netip.Addr
	for _, a := range found {
		ip, ok := netip.AddrFromSlice(a.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap().WithZone(a.Zone)
		if ip.Is4() {
			return ip, false, nil
		}
		if !first.IsValid() {
			first = ip
		}
	}
	if !first.IsValid() {
		return netip.Addr{}, false, errors.New("no address")
	}
	return first, false, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

var (
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	// Not globally reachable, after Python's ipaddress is_global (3.13). Multicast is checked apart.
	nonPublic = prefixes(
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4",
		// ::/8 holds ::, ::1, the IPv4-compatible and -translated ranges and the local NAT64
		// 64:ff9b:1::/48. Python only lists some of these; none is reachable on the Internet.
		"::/8", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "fc00::/7",
		"fe80::/10",
		// Deprecated site-local, which Python counts as global.
		"fec0::/10",
	)
	// Globally reachable ranges inside nonPublic, as in Python.
	publicExceptions = prefixes(
		"192.0.0.9/32", "192.0.0.10/32",
		"2001:1::1/128", "2001:1::2/128", "2001:3::/32", "2001:4:112::/48", "2001:20::/28", "2001:30::/28",
	)
)

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, p := range list {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

// public reports whether ip is globally reachable. IPv4-mapped and NAT64 addresses are judged by the
// IPv4 address they hold.
func public(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.WithZone("").Unmap()
	if nat64.Contains(ip) {
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	if ip.IsMulticast() {
		return false
	}
	for _, p := range publicExceptions {
		if p.Contains(ip) {
			return true
		}
	}
	for _, p := range nonPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// pinnedDial connects only to t: the transport asks for the URL's host and port, and gets a
// connection to the checked IP. Any other address is refused, so a client can never reach a host
// that was not checked, even through a connection it opens on its own.
func pinnedDial(t target) func(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err == nil && (network == "tcp" || network == "tcp4" || network == "tcp6") && strings.EqualFold(host, t.host) {
			if p, err := strconv.Atoi(port); err == nil && p == t.port {
				return d.DialContext(ctx, "tcp", net.JoinHostPort(t.ip.String(), port))
			}
		}
		return nil, fmt.Errorf("refused to connect to %s: not the checked address", addr)
	}
}

// MARK: Sessions

// A session keeps cookies between requests. Each request gets a client of its own, whose dialer
// reaches only that request's checked address, so no connection is shared between hosts.
type session interface {
	do(ctx context.Context, t target, r request) (*response, error)
	setCookie(u *url.URL, name, value string)
}

type response struct {
	status int
	header http.Header
	body   io.ReadCloser
}

// closer closes the client that a response came from along with its body.
type closer struct {
	io.ReadCloser
	after func()
}

func (c *closer) Close() error {
	err := c.ReadCloser.Close()
	c.after()
	return err
}

// The headers of a Safari navigation, in Safari's order.
var safariHeaders = [][2]string{
	{"sec-fetch-dest", "document"},
	{"user-agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.2 Safari/605.1.15"},
	{"accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
	{"sec-fetch-site", "none"},
	{"sec-fetch-mode", "navigate"},
	{"accept-language", "en-US,en;q=0.9"},
	{"priority", "u=0, i"},
	{"accept-encoding", "gzip, deflate, br, zstd"},
}

// safariSession sends Safari's TLS and HTTP/2 fingerprint.
type safariSession struct{ jar *fcookiejar.Jar }

func newSafariSession() *safariSession {
	jar, _ := fcookiejar.New(nil)
	return &safariSession{jar: jar}
}

// safariWithoutSCT is Safari's hello without the signed_certificate_timestamp extension. The
// TLS 1.3 handshake of bogdanfinn/utls fails to verify the server's CertificateVerify for some
// servers (LinkedIn) when the hello asks for both the SCT and the OCSP status. Dropping either
// avoids it. It is used only for a host that fails that way, since it changes the fingerprint.
var safariWithoutSCT = func() profiles.ClientProfile {
	base := profiles.Safari_27_2
	id := base.GetClientHelloId()
	factory := id.SpecFactory
	id.SpecFactory = func() (utls.ClientHelloSpec, error) {
		spec, err := factory()
		if err != nil {
			return spec, err
		}
		kept := make([]utls.TLSExtension, 0, len(spec.Extensions))
		for _, e := range spec.Extensions {
			if _, sct := e.(*utls.SCTExtension); !sct {
				kept = append(kept, e)
			}
		}
		spec.Extensions = kept
		return spec, nil
	}
	return profiles.NewClientProfile(id, base.GetSettings(), base.GetSettingsOrder(), base.GetPseudoHeaderOrder(), base.GetConnectionFlow(),
		base.GetPriorities(), base.GetHeaderPriority(), base.GetStreamID(), base.GetAllowHTTP(), base.GetHttp3Settings(), base.GetHttp3SettingsOrder(),
		base.GetHttp3PriorityParam(), nil, false)
}()

func (s *safariSession) do(ctx context.Context, t target, r request) (*response, error) {
	resp, err := s.send(ctx, t, r, profiles.Safari_27_2)
	if err != nil && strings.Contains(err.Error(), "invalid signature by the server certificate") {
		// The handshake failed, so nothing was sent and it is safe to try again.
		return s.send(ctx, t, r, safariWithoutSCT)
	}
	return resp, err
}

func (s *safariSession) send(ctx context.Context, t target, r request, profile profiles.ClientProfile) (*response, error) {
	options := []tls_client.HttpClientOption{
		tls_client.WithClientProfile(profile),
		tls_client.WithNotFollowRedirects(),
		tls_client.WithDialContext(pinnedDial(t)),
		tls_client.WithCookieJar(s.jar),
		// The dial hook covers TCP only, so QUIC would bypass it.
		tls_client.WithDisableHttp3(),
		// No timer of the client's own: the context's deadline covers the whole fetch.
		tls_client.WithTimeoutMilliseconds(0),
	}
	if testRoots != nil {
		options = append(options, tls_client.WithTransportOptions(&tls_client.TransportOptions{RootCAs: testRoots}))
	}
	client, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), options...)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if r.body != "" {
		body = strings.NewReader(r.body)
	}
	req, err := fhttp.NewRequestWithContext(ctx, r.method, r.address, body)
	if err != nil {
		client.Close()
		return nil, err
	}
	header := fhttp.Header{}
	order := make([]string, 0, len(safariHeaders)+2)
	for _, h := range safariHeaders {
		header.Set(h[0], h[1])
		order = append(order, h[0])
	}
	if r.contentType != "" {
		header.Set("Content-Type", r.contentType)
		order = append(order, "content-type")
	}
	header[fhttp.HeaderOrderKey] = append(order, "cookie")
	req.Header = header
	resp, err := client.Do(req)
	if err != nil {
		client.Close()
		return nil, err
	}
	return &response{status: resp.StatusCode, header: http.Header(resp.Header), body: &closer{resp.Body, client.Close}}, nil
}

func (s *safariSession) setCookie(u *url.URL, name, value string) {
	s.jar.SetCookies(u, []*fhttp.Cookie{{Name: name, Value: value, Path: "/"}})
}

// MARK: Fallbacks
//
// Workarounds for sites that block a fetch, found by trial against tests/bots.py of the Python
// version. With Options.Fallbacks off none of this applies.

// refusals are the statuses of a blocked fetch. 202 and 405 are AWS WAF's challenge and CAPTCHA.
var refusals = map[int]bool{202: true, 401: true, 403: true, 405: true, 429: true}

// botChecks mark the pages of Anubis and Akamai, which answer 200.
var botChecks = [][]byte{[]byte(`id="anubis_version"`), []byte(`id="sec-if-cpt-container"`)}

// agents are the link previews of Slack and iMessage.
var agents = []string{
	"Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_11_1) AppleWebKit/601.2.4 (KHTML, like Gecko) Version/9.0.1 Safari/601.2.4 facebookexternalhit/1.1 Facebot Twitterbot/1.0",
}

// blocked means the site answered with a bot check. Another user agent may get through.
type blocked struct{ *Unreadable }

func (b *blocked) Unwrap() error { return b.Unreadable }

func checkBlocked(fallbacks bool, status int, body []byte) error {
	if !fallbacks {
		return nil
	}
	if refusals[status] {
		return &blocked{&Unreadable{Msg: fmt.Sprintf("could not load the page: HTTP %d", status)}}
	}
	for _, mark := range botChecks {
		if bytes.Contains(body, mark) {
			return &blocked{&Unreadable{Msg: "could not load the page: blocked by a bot check"}}
		}
	}
	return nil
}

// plainSession is a plain Go client with another user agent, for the fallbacks.
type plainSession struct {
	jar   *cookiejar.Jar
	agent string
}

func newPlainSession(agent string) *plainSession {
	jar, _ := cookiejar.New(nil)
	return &plainSession{jar: jar, agent: agent}
}

func (s *plainSession) do(ctx context.Context, t target, r request) (*response, error) {
	transport := &http.Transport{
		// No proxy: it would do its own lookup of the host.
		Proxy:             nil,
		DialContext:       pinnedDial(t),
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{RootCAs: testRoots},
	}
	client := &http.Client{
		Transport:     transport,
		Jar:           s.jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var body io.Reader
	if r.body != "" {
		body = strings.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.address, body)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, err
	}
	req.Header.Set("User-Agent", s.agent)
	req.Header.Set("Accept", "*/*")
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, err
	}
	return &response{status: resp.StatusCode, header: resp.Header, body: &closer{resp.Body, transport.CloseIdleConnections}}, nil
}

func (s *plainSession) setCookie(u *url.URL, name, value string) {
	s.jar.SetCookies(u, []*http.Cookie{{Name: name, Value: value, Path: "/"}})
}

// MARK: Text

// decode returns body as text in the named charset, or UTF-8 when the name is empty or unknown.
// Invalid bytes become U+FFFD.
func decode(body []byte, name string) string {
	if name != "" {
		if enc, _ := charset.Lookup(name); enc != nil {
			if out, err := enc.NewDecoder().Bytes(body); err == nil {
				body = out
			}
		}
	}
	if utf8.Valid(body) {
		return string(body)
	}
	var b strings.Builder
	b.Grow(len(body))
	for _, r := range string(body) {
		b.WriteRune(r)
	}
	return b.String()
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
