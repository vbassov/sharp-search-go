package challenge

import (
	"context"
	"crypto/sha256"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as the child: Run starts it again with CHALLENGE_TEST_CHILD set, and
// TestMain hands control to ChildMain, as main would for "__challenge".
func TestMain(m *testing.M) {
	switch os.Getenv("CHALLENGE_TEST_CHILD") {
	case "":
	case "hang": // a child that never answers, for the hard timeout
		time.Sleep(time.Hour)
		os.Exit(0)
	case "nowatchdog": // a child without the soft heap cap, for the hard memory limit
		heapWatchdog = false
		os.Exit(ChildMain())
	default:
		os.Exit(ChildMain())
	}
	if os.Getenv("CHALLENGE_TEST_STDERR") != "" {
		childStderr = os.Stderr
	}
	exePath, _ = os.Executable()
	childEnv = []string{"CHALLENGE_TEST_CHILD=1"}
	os.Exit(m.Run())
}

const page = "https://site.test/checked"

// BOT_CHECK from tests/test.py of the Python version.
const botCheck = `<form method="GET" action="/checked"><input type="hidden" name="solution"></form><script>document.cookie = "passed=1";` +
	`document.addEventListener("DOMContentLoaded", async () => { const form = document.forms[0];` +
	`form.elements.namedItem("solution").value = await (async (e) => e + e)("ab"); form.requestSubmit() })</script>`

func run(t *testing.T, html string) (*Step, error) {
	t.Helper()
	return Run(context.Background(), page, html)
}

func TestBotCheck(t *testing.T) {
	t.Parallel()
	got, err := run(t, botCheck)
	if err != nil {
		t.Fatal(err)
	}
	want := &Step{Method: "GET", URL: "https://site.test/checked?solution=abab", Cookie: "passed=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestSucuriCookieThenReload(t *testing.T) {
	t.Parallel()
	// atob decodes to: document.cookie="sucuri_cloudproxy=abc123; path=/"; location.reload();
	html := `<script>var S='ZG9jdW1lbnQuY29va2llPSJzdWN1cmlfY2xvdWRwcm94eT1hYmMxMjM7IHBhdGg9LyI7IGxvY2F0aW9uLnJlbG9hZCgpOw==';eval(atob(S))</script>`
	got, err := run(t, html)
	if err != nil {
		t.Fatal(err)
	}
	want := &Step{Method: "GET", URL: page, Cookie: "sucuri_cloudproxy=abc123"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestFormAutoSubmitIsURLEncoded(t *testing.T) {
	t.Parallel()
	html := `<body onload="document.getElementById('f').submit()"><form id="f" method="POST" action="/login">
<input name="user" value="a b"><input type="hidden" name="t" value="x&amp;y&eacute;"><textarea name="msg">hi
there</textarea>
<select name="s"><option value="1">one<option value="2" selected>two</select>
<input type="checkbox" name="c" checked><input type="checkbox" name="d">
<input type="radio" name="r" value="1"><input type="radio" name="r" value="2" checked>
<input type="text" name="off" value="no" disabled><input type="submit" name="go" value="Go"></form></body>`
	got, err := run(t, html)
	if err != nil {
		t.Fatal(err)
	}
	want := &Step{Method: "POST", URL: "https://site.test/login", Type: "application/x-www-form-urlencoded",
		Body: "user=a+b&t=x%26y%C3%A9&msg=hi%0D%0Athere&s=2&c=on&r=2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestFormWithFileIsMultipart(t *testing.T) {
	t.Parallel()
	html := `<form method="post" enctype="multipart/form-data" action="/up"><input name="title" value="hello">
<input type="file" name="doc"></form><script>document.forms[0].submit()</script>`
	got, err := run(t, html)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Method != "POST" || got.URL != "https://site.test/up" {
		t.Fatalf("got %+v", got)
	}
	if !strings.HasPrefix(got.Type, "multipart/form-data; boundary=----WebKitFormBoundary") {
		t.Fatalf("type %q", got.Type)
	}
	boundary := strings.TrimPrefix(got.Type, "multipart/form-data; boundary=")
	for _, part := range []string{
		"--" + boundary + "\r\nContent-Disposition: form-data; name=\"title\"\r\n\r\nhello\r\n",
		"Content-Disposition: form-data; name=\"doc\"; filename=\"\"\r\nContent-Type: application/octet-stream\r\n\r\n\r\n",
		"--" + boundary + "--\r\n",
	} {
		if !strings.Contains(got.Body, part) {
			t.Errorf("body lacks %q:\n%q", part, got.Body)
		}
	}
}

func TestMultipartFormOfTextOnlyIsURLEncoded(t *testing.T) {
	t.Parallel()
	html := `<form method="post" enctype="multipart/form-data" action="/m"><input name="a" value="1"></form><script>document.forms[0].submit()</script>`
	got, err := run(t, html)
	if err != nil {
		t.Fatal(err)
	}
	want := &Step{Method: "POST", URL: "https://site.test/m", Type: "application/x-www-form-urlencoded", Body: "a=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestPageWithoutScriptsHasNoNavigation(t *testing.T) {
	t.Parallel()
	got, err := run(t, `<html><body><p>Hello</p><form action="/x"><input name="a"></form></body></html>`)
	if err != nil || got != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSetTimeoutRedirect(t *testing.T) {
	t.Parallel()
	start := time.Now()
	got, err := run(t, `<script>setTimeout(function () { location.href = "/later?x=1" }, 300)</script>`)
	if err != nil {
		t.Fatal(err)
	}
	want := &Step{Method: "GET", URL: "https://site.test/later?x=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestTimersStopAfterWaitLimit(t *testing.T) {
	t.Parallel()
	// A redirect after 8 s is too late: the scripts run for 5 s.
	start := time.Now()
	got, err := run(t, `<script>setTimeout(function () { location.href = "/late" }, 8000)</script>`)
	if err != nil || got != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if d := time.Since(start); d < 4*time.Second || d > 8*time.Second {
		t.Errorf("took %v, want about 5 s", d)
	}
}

func TestInfiniteLoopIsStopped(t *testing.T) {
	t.Parallel()
	start := time.Now()
	got, err := run(t, `<script>for (;;) {}</script>`)
	if got != nil {
		t.Fatalf("got %+v", got)
	}
	_ = err // nil (the solver stopped it) or an error (the hard timeout) are both fine
	if d := time.Since(start); d > hardTimeout+3*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestInfiniteLoopInTimerIsStopped(t *testing.T) {
	t.Parallel()
	start := time.Now()
	got, err := run(t, `<script>setTimeout(function () { for (;;) {} }, 10); setInterval(function () {}, 1)</script>`)
	if got != nil || err != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if d := time.Since(start); d > hardTimeout {
		t.Errorf("took %v", d)
	}
}

func TestMemoryBombsAreStopped(t *testing.T) {
	for name, script := range map[string]string{
		"array":      `const kept = []; for (;;) kept.push(new Array(1e6).fill(Math.random()))`,
		"typedarray": `const kept = []; for (;;) kept.push(new Uint8Array(5e7).fill(1))`,
		"string":     `let s = "x"; for (;;) s += s`,
		"huge":       `new Uint8Array(1e9).fill(1)`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			got, _ := run(t, "<script>"+script+"</script>")
			if got != nil {
				t.Fatalf("got %+v", got)
			}
			if d := time.Since(start); d > hardTimeout+3*time.Second {
				t.Errorf("took %v", d)
			}
		})
	}
	t.Run("parent survives", func(t *testing.T) {
		got, err := run(t, botCheck)
		if err != nil || got == nil {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
}

// With the soft heap cap off, only the hard limit of the process is left. On Windows that is the
// job object. (On Linux it is RLIMIT_DATA, which the tests cannot check from here; elsewhere nothing.)
func TestHardMemoryLimitKillsTheChild(t *testing.T) {
	if hardLimit := hasHardMemoryLimit(); !hardLimit {
		t.Skip("no hard memory limit on this platform")
	}
	old := childEnv
	childEnv = []string{"CHALLENGE_TEST_CHILD=nowatchdog"}
	defer func() { childEnv = old }()
	start := time.Now()
	got, err := run(t, `<script>const kept = []; for (;;) kept.push(new Uint8Array(2e7).fill(1))</script>`)
	t.Logf("took %v: %v", time.Since(start), err)
	if got != nil || err == nil {
		t.Fatalf("got %+v, %v; want the child to be killed", got, err)
	}
	if d := time.Since(start); d > hardTimeout {
		t.Errorf("took %v", d)
	}
}

func TestHardTimeoutKillsAChildThatHangs(t *testing.T) {
	oldEnv, oldTimeout := childEnv, hardTimeout
	childEnv = []string{"CHALLENGE_TEST_CHILD=hang"}
	hardTimeout = time.Second
	defer func() { childEnv, hardTimeout = oldEnv, oldTimeout }()
	start := time.Now()
	got, err := run(t, `<p>x</p>`)
	if got != nil || err == nil {
		t.Fatalf("got %+v, %v; want an error", got, err)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := Run(ctx, page, botCheck); got != nil || err == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestMissingExecutableIsAnError(t *testing.T) {
	old := exePath
	exePath = "no-such-binary-for-challenge-tests"
	defer func() { exePath = old }()
	if got, err := run(t, botCheck); got != nil || err == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// Cases that run in the same way: the scripts of html must end in navigation want (nil for none).
func TestScripts(t *testing.T) {
	get := func(rest string) *Step { return &Step{Method: "GET", URL: "https://site.test" + urlish.Replace(rest)} }
	cases := []struct {
		name, html string
		want       *Step
	}{
		{"script that throws", `<script>throw new Error("boom")</script>`, nil},
		{"syntax error", `<script>var = ;</script>`, nil},
		{"throw then a working script", `<script>undefinedFunction()</script><script>location.href = "/ok"</script>`, get("/ok")},
		{"unhandled rejection", `<script>Promise.reject(new Error("x")); null.x</script>`, nil},
		{"fetch is answered", `<script>fetch("/api").then(function (r) { location.href = "/after?s=" + r.status + "&ok=" + r.ok })</script>`, get("/after?s=204&ok=true")},
		{"fetch text", `<script>fetch("/api", {method: "POST", body: "x"}).then(function (r) { return r.text() }).then(function (t) { location.href = "/t?" + t.length })</script>`, get("/t?0")},
		{"xhr is answered", `<script>var x = new XMLHttpRequest(); x.open("GET", "/api"); x.onload = function () { location.href = "/x?s=" + x.status }; x.send()</script>`, get("/x?s=204")},
		{"beacon", `<script>if (navigator.sendBeacon("/b", "x")) location.href = "/beacon"</script>`, get("/beacon")},
		{"fetch alone does not navigate", `<script>fetch("/a"); fetch("/b"); var x = new XMLHttpRequest(); x.open("POST", "/c"); x.send("d")</script>`, nil},
		{"location.href", `<script>location.href = "/next?a=1#frag"</script>`, get("/next?a=1")},
		{"absolute url", `<script>location.href = "https://site.test:8443/p"</script>`, get(":8443/p")},
		{"relative url", `<script>location.href = "up"</script>`, get("/up")},
		{"assign", `<script>location.assign("/assigned")</script>`, get("/assigned")},
		{"replace", `<script>location.replace("/replaced")</script>`, get("/replaced")},
		{"window.location", `<script>window.location = "/w"</script>`, get("/w")},
		{"bare location", `<script>location = "/b"</script>`, get("/b")},
		{"document.location", `<script>document.location = "/d"</script>`, get("/d")},
		{"location.pathname", `<script>location.pathname = "/p2"</script>`, get("/p2")},
		{"reload", `<script>location.reload()</script>`, get("/checked")},
		{"first navigation wins", `<script>location.href = "/one"; location.href = "/two"</script>`, get("/one")},
		{"javascript url is no navigation", `<script>location.href = "javascript:void(0)"; setTimeout(function () { location.href = "/real" }, 10)</script>`, get("/real")},
		{"hash change is no navigation", `<script>location.hash = "#a"; history.pushState({}, "", "/pushed"); setTimeout(function () { location.href = "/real?h=" + location.hash + location.pathname }, 10)</script>`, get("/real?h=/pushed")},
		{"mailto is no navigation", `<script>location.href = "mailto:a@b.c"</script>`, nil},
		{"DOMContentLoaded and load", `<script>
document.addEventListener("DOMContentLoaded", function () { window.addEventListener("load", function () { location.href = "/loaded?rs=" + document.readyState }) })</script>`, get("/loaded?rs=complete")},
		{"readyState while loading", `<script>var rs = document.readyState; document.addEventListener("DOMContentLoaded", function () { location.href = "/r?" + rs + "&" + document.readyState })</script>`, get("/r?loading&interactive")},
		{"window.onload", `<script>window.onload = function () { location.href = "/onload" }</script>`, get("/onload")},
		{"body onload attribute", `<body onload="location.href='/attr'">`, get("/attr")},
		{"meta refresh", `<meta http-equiv="refresh" content="0; url=/meta">`, get("/meta")},
		{"meta refresh without url", `<meta http-equiv="refresh" content="0">`, get("/checked")},
		{"setInterval", `<script>var n = 0, id = setInterval(function () { if (++n == 3) { clearInterval(id); location.href = "/i" + n } }, 5)</script>`, get("/i3")},
		{"clearTimeout", `<script>var t = setTimeout(function () { location.href = "/cleared" }, 10); clearTimeout(t); setTimeout(function () { location.href = "/kept" }, 50)</script>`, get("/kept")},
		{"timer arguments", `<script>setTimeout(function (a, b) { location.href = "/args?" + a + b }, 0, "x", "y")</script>`, get("/args?xy")},
		{"timer with a string", `<script>setTimeout("location.href = '/str'", 0)</script>`, get("/str")},
		{"promise chain", `<script>Promise.resolve(1).then(function (v) { return v + 1 }).then(function (v) { location.href = "/p" + v })</script>`, get("/p2")},
		{"async await", `<script>(async function () { await null; await new Promise(function (r) { setTimeout(r, 5) }); location.href = "/aw" })()</script>`, get("/aw")},
		{"GET form with fields", `<form action="/s" method="get"><input name="q" value="a b"><input name="e" value=""><button id="b" name="go" value="x">go</button></form><script>document.getElementById("b").click()</script>`, get("/s?q=a+b&e=&go=x")},
		{"form without action", `<form><input name="a" value="1"></form><script>document.forms[0].submit()</script>`, get("/checked?a=1")},
		{"form action replaces the query", `<form action="/s?old=1"><input name="a" value="1"></form><script>document.forms[0].submit()</script>`, get("/s?a=1")},
		{"requestSubmit fires submit", `<form action="/s"><input name="a" value="1"></form><script>document.forms[0].addEventListener("submit", function () { location.href = "/handler" }); document.forms[0].requestSubmit()</script>`, get("/handler")},
		{"submit prevented", `<form action="/s"></form><script>var f = document.forms[0]; f.addEventListener("submit", function (e) { e.preventDefault() }); f.requestSubmit(); setTimeout(function () { location.href = "/prevented" }, 5)</script>`, get("/prevented")},
		{"submit() skips the submit event", `<form action="/s"></form><script>var f = document.forms[0]; f.addEventListener("submit", function (e) { e.preventDefault() }); f.submit()</script>`, get("/s?")},
		{"submit button click", `<form action="/s"><input name="a" value="1"><input type="submit" name="go" value="Go"></form><script>document.querySelector("input[type=submit]").click()</script>`, get("/s?a=1&go=Go")},
		{"formaction on the button", `<form action="/s"><button formaction="/other" formmethod="get">x</button></form><script>document.querySelector("button").click()</script>`, get("/other?")},
		{"form named access", `<form action="/s"><input name="solution"></form><script>document.forms[0].solution.value = "z"; document.forms[0].submit()</script>`, get("/s?solution=z")},
		{"form elements by index and name", `<form action="/s"><input name="a" value="1"><input name="b" value="2"></form><script>var f = document.forms[0]; f.elements.b.value = "x" + f.elements[0].value + f.length; f.submit()</script>`, get("/s?a=1&b=x12")},
		{"form with the form attribute", `<form id="f" action="/s"></form><input form="f" name="out" value="1"><script>document.getElementById("f").submit()</script>`, get("/s?out=1")},
		{"disabled fieldset", `<form action="/s"><fieldset disabled><input name="a" value="1"></fieldset><input name="b" value="2"></form><script>document.forms[0].submit()</script>`, get("/s?b=2")},
		{"select by value", `<form action="/s"><select name="s"><option value="a">A<option value="b">B</select></form><script>document.forms[0].s.value = "b"; document.forms[0].submit()</script>`, get("/s?s=b")},
		{"checkbox by property", `<form action="/s"><input type="checkbox" name="c" value="v"></form><script>document.forms[0].c.checked = true; document.forms[0].submit()</script>`, get("/s?c=v")},
		{"radio group", `<form action="/s"><input type="radio" name="r" value="1" checked><input type="radio" name="r" value="2"></form><script>document.querySelector("input[value='2']").checked = true; document.forms[0].submit()</script>`, get("/s?r=2")},
		{"build a form with the DOM", `<script>var f = document.createElement("form"); f.method = "post"; f.action = "/built"; var i = document.createElement("input"); i.type = "hidden"; i.name = "k"; i.value = "v"; f.appendChild(i); document.body.appendChild(f); f.submit()</script>`,
			&Step{Method: "POST", URL: "https://site.test/built", Type: "application/x-www-form-urlencoded", Body: "k=v"}},
		{"form from innerHTML", `<div id="d"></div><script>document.getElementById("d").innerHTML = '<form action="/inner"><input name="n" value="1"></form>'; document.forms[0].submit()</script>`, get("/inner?n=1")},
		{"anchor click", `<a id="a" href="/link?x=1">x</a><script>document.getElementById("a").click()</script>`, get("/link?x=1")},
		{"anchor href property", `<a id="a" href="/link">x</a><script>location.href = document.getElementById("a").href + "!"</script>`, get("/link!")},
		{"base href", `<base href="https://other.test/dir/"><script>location.href = "rel"</script>`, &Step{Method: "GET", URL: "https://other.test/dir/rel"}},
		{"element ids are globals", `<div id="box"></div><script>box.setAttribute("data-x", "1"); location.href = "/g?" + box.dataset.x</script>`, get("/g?1")},
		{"var shadows an element id", `<div id="box"></div><script>var box = 5; location.href = "/v" + box</script>`, get("/v5")},
		{"dataset and classList", `<div id="d" class="a b"></div><script>var d = document.getElementById("d"); d.dataset.fooBar = "1"; d.classList.add("c"); d.classList.remove("a"); d.classList.toggle("e");
location.href = "/c?" + d.className + "&" + d.getAttribute("data-foo-bar") + "&" + d.classList.contains("b")</script>`, get("/c?b c e&1&true")},
		{"selectors", `<div id="a"><p class="x y">1</p><p class="y">2</p><span>3</span></div><ul><li>a<li>b<li>c</ul><script>
var r = [document.querySelectorAll("p.y").length, document.querySelector("#a > span").textContent, document.querySelectorAll("li:nth-child(2n+1)").length,
document.querySelector("p + p").textContent, document.querySelectorAll("[class~=x], span").length, document.querySelectorAll("div p:not(.x)").length,
document.getElementsByTagName("li").length, document.getElementsByClassName("y").length, document.querySelector("li:last-child").textContent, document.querySelector("p").closest("div").id];
location.href = "/q?" + r.join(",")</script>`, get("/q?2,3,2,2,2,1,3,2,c,a")},
		{"createElement and tree edits", `<div id="r"></div><script>var r = document.getElementById("r"), a = document.createElement("b"), t = document.createTextNode("hi");
a.appendChild(t); r.appendChild(a); r.insertBefore(document.createElement("i"), a); r.appendChild(document.createComment("c"));
location.href = "/t?" + r.innerHTML + "&" + r.children.length + "&" + r.firstChild.nodeName + "&" + a.parentNode.id + "&" + (a.nextSibling.nodeType)</script>`, get("/t?<i></i><b>hi</b><!--c-->&2&I&r&8")},
		{"innerHTML and textContent", `<div id="r"><p>a</p></div><script>var r = document.getElementById("r"); r.innerHTML = "<span>x &amp; y</span><br>"; var s = r.textContent; r.textContent = "<z>"; location.href = "/h?" + s + "|" + r.innerHTML</script>`, get("/h?x & y|&lt;z&gt;")},
		{"document.write", `<script>document.write('<form action="/w"><input name="a" value="1"></form>'); document.forms[0].submit()</script>`, get("/w?a=1")},
		{"dynamic inline script", `<script>var s = document.createElement("script"); s.textContent = "location.href = '/dyn'"; document.head.appendChild(s)</script>`, get("/dyn")},
		{"script with src does not run", `<script src="/x.js">location.href = "/wrong"</script><script>location.href = "/right"</script>`, get("/right")},
		{"other script types do not run", `<script type="text/template">location.href = "/wrong"</script><script type="application/json">{}</script><script type="text/javascript">location.href = "/js"</script>`, get("/js")},
		{"noscript does not run", `<noscript><script>location.href = "/wrong"</script></noscript>`, nil},
		{"currentScript", `<script id="me">location.href = "/cs?" + document.currentScript.id</script>`, get("/cs?me")},
		{"scripts run in order and share globals", `<script>var a = 1; let b = 2; function f() { return a + b }</script><script>location.href = "/o" + f()</script>`, get("/o3")},
		{"cookie attributes", `<script>document.cookie = "a=1"; document.cookie = "b=2; path=/"; document.cookie = "c=3; expires=Thu, 01 Jan 1970 00:00:00 GMT"; document.cookie = "a=; max-age=0";
document.cookie = "s=1; secure"; document.cookie = "d=4; domain=other.test"; document.cookie = "e=5; domain=site.test"; location.href = "/c?" + document.cookie</script>`,
			&Step{Method: "GET", URL: "https://site.test/c?b=2;%20s=1;%20e=5", Cookie: "b=2; s=1; e=5"}},
		{"cookie of the target path", `<script>document.cookie = "root=1; path=/"; document.cookie = "deep=2; path=/deep"; location.href = "/deep/page"</script>`,
			&Step{Method: "GET", URL: "https://site.test/deep/page", Cookie: "deep=2; root=1"}},
		{"cookie without name", `<script>document.cookie = "novalue"; location.href = "/n"</script>`, &Step{Method: "GET", URL: "https://site.test/n", Cookie: "novalue"}},
		{"sha-256", `<script>crypto.subtle.digest("SHA-256", new TextEncoder().encode("abc")).then(function (b) { location.href = "/h?" + Array.from(new Uint8Array(b)).map(function (x) { return x.toString(16).padStart(2, "0") }).join("") })</script>`,
			get("/h?ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")},
		{"sha-1 and sha-512 sizes", `<script>Promise.all([crypto.subtle.digest("SHA-1", new Uint8Array([97, 98, 99])), crypto.subtle.digest({name: "SHA-384"}, new ArrayBuffer(3)), crypto.subtle.digest("SHA-512", new Uint8Array(8).subarray(2, 4))]).then(function (r) { location.href = "/sz?" + r.map(function (b) { return b.byteLength }).join(",") })</script>`, get("/sz?20,48,64")},
		{"digest of unknown algorithm", `<script>crypto.subtle.digest("MD5", new Uint8Array(1)).catch(function (e) { location.href = "/e?" + e.name })</script>`, get("/e?NotSupportedError")},
		{"proof of work", `<script>(async function () { var n = 0; for (;;) { var h = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode("challenge" + n))); if (h[0] === 0 && (h[1] >> 4) === 0) break; n++ } location.href = "/pow?n=" + n })()</script>`, get("/pow?n=" + powNonce())},
		{"random", `<script>var a = new Uint8Array(16); crypto.getRandomValues(a); var u = crypto.randomUUID(); location.href = "/r?" + (a.some(function (x) { return x != 0 })) + u.length + u.charAt(14)</script>`, get("/r?true364")},
		{"atob and btoa", `<script>location.href = "/b?" + btoa("hi") + "&" + atob(" aG k=") + "&" + atob("aGk") + "&" + (function () { try { atob("a") } catch (e) { return e.name } })() + "&" + (function () { try { btoa("\u0100") } catch (e) { return e.name } })()</script>`,
			get("/b?aGk=&hi&hi&InvalidCharacterError&InvalidCharacterError")},
		{"TextEncoder and TextDecoder", `<script>var b = new TextEncoder().encode("h\u00e9\u20ac"); location.href = "/te?" + b.length + new TextDecoder().decode(b).length + new TextDecoder("latin1").decode(new Uint8Array([0xe9])).charCodeAt(0)</script>`, get("/te?6" + "3" + "233")},
		{"navigator", `<script>location.href = "/n?" + navigator.webdriver + "&" + (typeof navigator.userAgent) + "&" + (navigator.userAgent.indexOf("Chrome") > 0) + "&" + navigator.languages.length + "&" + navigator.plugins.length</script>`, get("/n?false&string&true&2&5")},
		{"window globals", `<script>location.href = "/w?" + (window === self) + (window === globalThis) + (window.top === window) + (typeof window.innerWidth) + (typeof performance.now()) + (typeof localStorage.getItem) + (screen.width > 0) + (typeof Intl.DateTimeFormat().resolvedOptions().timeZone)</script>`, get("/w?truetruetruenumbernumberfunctiontruestring")},
		{"storage", `<script>localStorage.setItem("a", 1); localStorage.b = 2; sessionStorage.x = "y"; location.href = "/s?" + localStorage.a + localStorage.getItem("b") + localStorage.length + sessionStorage.x + localStorage.nothing</script>`, get("/s?122yundefined")},
		{"events bubble and capture", `<div id="o"><p id="i"></p></div><script>var log = [], o = document.getElementById("o"), i = document.getElementById("i");
o.addEventListener("click", function () { log.push("o-cap") }, true); o.addEventListener("click", function () { log.push("o") }); i.addEventListener("click", function (e) { log.push("i"); e.stopPropagation() });
document.addEventListener("click", function () { log.push("doc") }); i.dispatchEvent(new Event("click", {bubbles: true})); o.dispatchEvent(new MouseEvent("click", {bubbles: true}));
location.href = "/ev?" + log.join(",")</script>`, get("/ev?o-cap,i,o-cap,o,doc")},
		{"custom events", `<script>var got; document.addEventListener("hello", function (e) { got = e.detail.n + e.type }, {once: true}); document.dispatchEvent(new CustomEvent("hello", {detail: {n: 7}})); document.dispatchEvent(new CustomEvent("hello", {detail: {n: 8}})); location.href = "/ce?" + got</script>`, get("/ce?7hello")},
		{"inline handler attribute", `<button id="b" onclick="location.href='/inline?'+this.id">x</button><script>document.getElementById("b").click()</script>`, get("/inline?b")},
		{"window message", `<script>window.addEventListener("message", function (e) { location.href = "/m?" + e.data }); postMessage("hi", "*")</script>`, get("/m?hi")},
		{"requestAnimationFrame", `<script>requestAnimationFrame(function (t) { location.href = "/raf?" + (typeof t) })</script>`, get("/raf?number")},
		{"structuredClone and JSON", `<script>var c = structuredClone({a: [1, {b: 2}]}); location.href = "/sc?" + JSON.stringify(c)</script>`, get(`/sc?{"a":[1,{"b":2}]}`)},
		{"URL and URLSearchParams", `<script>var u = new URL("/p?a=1&b=2", location.href); location.href = "/u?" + u.searchParams.get("b") + u.host + new URLSearchParams({x: "1 2"}).toString()</script>`, get("/u?2site.testx=1+2")},
		{"FormData", `<form id="f"><input name="a" value="1"><input name="b" value="2"></form><script>var d = new FormData(document.getElementById("f")); d.append("c", "3"); location.href = "/fd?" + Array.from(d.keys()).join("") + d.get("b")</script>`, get("/fd?abc2")},
		{"DOMParser", `<script>var d = new DOMParser().parseFromString("<p id=x>hi</p>", "text/html"); location.href = "/dp?" + d.getElementById("x").textContent + (d.location === null)</script>`, get("/dp?hitrue")},
		{"style and getComputedStyle", `<div id="d" style="color: red"></div><script>var d = document.getElementById("d"); d.style.display = "none"; d.style.backgroundColor = "blue";
location.href = "/st?" + d.style.color + d.style.display + d.getAttribute("style").length + getComputedStyle(d).display</script>`, get("/st?rednone50block")},
		{"jquery-like ready pattern", `<script>(function (f) { if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", f); else f() })(function () { location.href = "/ready" })</script>`, get("/ready")},
		{"deep recursion is an exception", `<script>function f() { return f() + 1 } try { f() } catch (e) { location.href = "/rec?" + (e instanceof RangeError || e.name) }</script>`, nil},
		{"deep nesting keeps the scripts", `<script>location.href = "/nest?" + document.querySelectorAll("div").length</script>` + strings.Repeat("<div>", 3000), get("/nest?0")},
		{"deep nesting within the limit", `<script>location.href = "/nest?" + document.querySelectorAll("div").length</script>` + strings.Repeat("<div>", 400), get("/nest?400")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := run(t, tc.html)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// powNonce is the first n for which SHA-256("challenge" + n) starts with 12 zero bits.
func powNonce() string {
	for n := 0; ; n++ {
		sum := sha256.Sum256([]byte("challenge" + strconv.Itoa(n)))
		if sum[0] == 0 && sum[1]>>4 == 0 {
			return strconv.Itoa(n)
		}
	}
}

// hasHardMemoryLimit says whether the platform confines the child's memory. On Linux that is
// RLIMIT_DATA, which this test cannot check where it is written (Windows); it is written for CI.
func hasHardMemoryLimit() bool { return runtime.GOOS == "windows" || runtime.GOOS == "linux" }

// urlish escapes what the URL parser escapes in a query, for expectations built from HTML.
var urlish = strings.NewReplacer("<", "%3C", ">", "%3E", " ", "%20", `"`, "%22")
