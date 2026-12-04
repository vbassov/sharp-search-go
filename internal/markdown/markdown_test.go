package markdown

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The files in testdata are fixtures, and the expected output next to them comes from the
// Python functions of fetch.py (page_text, links and charset_of), run by a script. The tests
// compare it byte for byte.

type fixture struct {
	Label       string `json:"label"`
	File        string `json:"file"`
	Base        string `json:"base"`
	ContentType string `json:"contentType"`
}

type expected struct {
	Charset *string `json:"charset"`
	Title   string  `json:"title"`
	Text    string  `json:"text"`
	Links   int     `json:"links"`
}

// charsetNames maps Python's codec names, in the expected files, to the names that CharsetOf
// returns. Those are the WHATWG names, which call latin-1 windows-1252, as browsers do.
var charsetNames = map[string]string{
	"utf-8":     "utf-8",
	"iso8859-1": "windows-1252",
	"cp1252":    "windows-1252",
	"iso8859-2": "iso-8859-2",
	"shift_jis": "shift_jis",
}

func readJSON(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestFixtures(t *testing.T) {
	var fixtures []fixture
	readJSON(t, "cases.json", &fixtures)
	if len(fixtures) < 15 {
		t.Fatalf("only %d fixtures", len(fixtures))
	}
	for _, f := range fixtures {
		t.Run(f.Label, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join("testdata", f.File))
			if err != nil {
				t.Fatal(err)
			}
			var want expected
			readJSON(t, f.Label+".expected.json", &want)

			wantCharset := ""
			if want.Charset != nil {
				var ok bool
				if wantCharset, ok = charsetNames[*want.Charset]; !ok {
					t.Fatalf("no name for Python's charset %q", *want.Charset)
				}
			}
			charset := CharsetOf(f.ContentType, body)
			if charset != wantCharset {
				t.Errorf("CharsetOf = %q, want %q", charset, wantCharset)
			}
			title, text := PageText(body, f.Base, charset)
			if title != want.Title {
				t.Errorf("title = %q, want %q", title, want.Title)
			}
			if text != want.Text {
				t.Errorf("text differs\n got: %q\nwant: %q", text, want.Text)
			}
			if links := LinkCount(body); links != want.Links {
				t.Errorf("LinkCount = %d, want %d", links, want.Links)
			}
		})
	}
}

func TestURLJoin(t *testing.T) {
	var joins []struct {
		Base   string  `json:"base"`
		Href   string  `json:"href"`
		Joined *string `json:"joined"`
		Defrag *string `json:"defrag"`
	}
	readJSON(t, "urljoin.json", &joins)
	for _, j := range joins {
		got, ok := urlJoin(j.Base, j.Href)
		switch {
		case j.Joined == nil && ok:
			t.Errorf("urlJoin(%q, %q) = %q, Python raises", j.Base, j.Href, got)
		case j.Joined != nil && (!ok || got != *j.Joined):
			t.Errorf("urlJoin(%q, %q) = %q (ok %v), want %q", j.Base, j.Href, got, ok, *j.Joined)
		}
		if j.Defrag != nil {
			if got := urlDefrag(j.Href); got != *j.Defrag {
				t.Errorf("urlDefrag(%q) = %q, want %q", j.Href, got, *j.Defrag)
			}
		}
	}
}

// The cases of the Markdown tests in tests/test.py of the Python version.
func TestPythonSuite(t *testing.T) {
	tests := []struct {
		name, body, base, title, text string
	}{
		{
			"content after html and in templates with undeclared utf-8",
			"<html><body><main><p>Post</p></main></body></html><template><p>A reply, sent after the page ✓</p></template>",
			"https://site.test/", "", "Post\n\nA reply, sent after the page ✓",
		},
		{
			"templates with only text are dropped",
			`<html><body><p>Docs</p><template id="config">{"theme": "dark", "name": "Docs"}</template></body></html>`,
			"https://site.test/", "", "Docs",
		},
		{
			"react streamed content",
			`<html><body><main><h1>Post</h1><!--$?--><template id="B:0"></template><p>Loading</p><!--/$--></main><div hidden id="S:0"><p>A reply</p></div><script>$RC("B:0","S:0")</script></body></html>`,
			"https://site.test/", "", "# Post\n\nA reply",
		},
		{
			"links",
			`<html><body><p><a href="#details">Details</a> of this page, <a href="/other#top">another page</a> and <a href="/ad?t=` + strings.Repeat("x", 600) + `">an ad</a></p></body></html>`,
			"https://site.test/page", "", "Details of this page, [another page](https://site.test/other#top) and an ad",
		},
		{
			"elements",
			"<html><title>T</title><nav>Menu</nav><h2>Steps</h2><ul><li>One</li><li>Two</li></ul><table><tr><td>a</td><td>b</td></tr></table><pre>x  = 1\n  y</pre><footer>Legal</footer></html>",
			"https://site.test/", "T", "## Steps\n\n- One\n- Two\n\n| a | b\n\n```\nx  = 1\n  y\n```",
		},
		{
			"form content is kept",
			`<html><body>Shop<form><h1>Board</h1><label>Price <b>10</b></label><input value="1"><select><option>IT</option></select><textarea>Note</textarea><button>Buy</button></form></body></html>`,
			"https://site.test/", "", "Shop\n\n# Board\n\nPrice 10",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(tt.body)
			title, text := PageText(body, tt.base, CharsetOf("", body))
			if title != tt.title || text != tt.text {
				t.Errorf("PageText = (%q, %q), want (%q, %q)", title, text, tt.title, tt.text)
			}
		})
	}
	if got := LinkCount([]byte(`<a href="/a">A</a><a href="#top">Top</a><a href=" ">None</a><a>None</a><a href="mailto:a@site.test">Mail</a>`)); got != 1 {
		t.Errorf("LinkCount = %d, want 1", got)
	}
}

// TestKnownDifferences pins down what the HTML5 parser does differently from lxml on broken
// HTML. These are not bugs of the port: the two parsers build different trees. Python's output
// is in known_differences.json, so a change in either side shows up here.
func TestKnownDifferences(t *testing.T) {
	var known []struct {
		File   string `json:"file"`
		Base   string `json:"base"`
		Python struct {
			Text  string `json:"text"`
			Links int    `json:"links"`
			Error string `json:"error"`
		} `json:"python"`
	}
	readJSON(t, "known_differences.json", &known)
	goOutput := map[string]struct {
		text  string
		links int
		why   string
	}{
		"snip_table_text.html":     {"straymore\n\n| a\n\nafter", 0, "text in a table moves in front of the table (foster parenting)"},
		"snip_entities_loose.html": {"a & b © c d A B &bogus; <", 0, "HTML5 decodes the legacy entities that have no semicolon"},
		"snip_textarea_pre.html":   {"<b>raw</b>l", 0, "the text of <xmp> is raw in HTML5"},
		"snip_a_block_in_p.html":   {"x\n\n[Block](https://site.test/b)\n\n[Second](https://site.test/b)", 3, "a block in a link in a paragraph closes the paragraph and splits the link"},
		"snip_only_comment.html":   {"", 0, "Python raises ParserError for a page without elements"},
		"snip_null_char.html":      {"ab", 0, "HTML5 drops a NUL, libxml2 splits the text there"},
	}
	if len(known) != len(goOutput) {
		t.Errorf("%d known differences in the file, %d in the test", len(known), len(goOutput))
	}
	for _, k := range known {
		t.Run(k.File, func(t *testing.T) {
			want, ok := goOutput[k.File]
			if !ok {
				t.Fatal("not listed in the test")
			}
			body, err := os.ReadFile(filepath.Join("testdata", k.File))
			if err != nil {
				t.Fatal(err)
			}
			_, text := PageText(body, k.Base, "utf-8")
			if text != want.text || LinkCount(body) != want.links {
				t.Errorf("(%q, %d), want (%q, %d): %s", text, LinkCount(body), want.text, want.links, want.why)
			}
			if k.Python.Error == "" && text == k.Python.Text {
				t.Errorf("same as Python now (%q): move it to the compared fixtures", text)
			}
		})
	}
}

// Undeclared pages are read as windows-1252, like browsers do, where lxml reads Latin-1. The two
// differ in the bytes 0x80 to 0x9f: curly quotes against control characters.
func TestUndeclaredLegacyBytes(t *testing.T) {
	body := []byte("<html><body><p>\x93quoted\x94 \xe9</p></body></html>")
	if charset := CharsetOf("text/html", body); charset != "" {
		t.Fatalf("CharsetOf = %q", charset)
	}
	if _, text := PageText(body, "https://site.test/", ""); text != "“quoted” é" {
		t.Errorf("text = %q", text)
	}
}

func TestCharsetOf(t *testing.T) {
	tests := []struct {
		name, contentType, body, want string
	}{
		{"header wins", "text/html; charset=iso-8859-2", "plain", "iso-8859-2"},
		{"header in quotes", `text/html; charset="UTF-8"`, "plain", "utf-8"},
		{"unknown header name", "text/html; charset=nonsense", "plain", "utf-8"},
		{"ascii", "", "plain", "utf-8"},
		{"empty", "", "", "utf-8"},
		{"utf-8", "text/html", "caf\xc3\xa9", "utf-8"},
		{"cut after the lead byte", "text/html", "caf\xc3", "utf-8"},
		{"three byte character cut short", "text/html", "ok \xe2\x9c", "utf-8"},
		{"four byte character cut short", "text/html", "ok \xf0\x9f\x8e", "utf-8"},
		{"lead byte at the end", "text/html", "caf\xe9", "utf-8"},
		{"bad byte at the end", "text/html", "caf\xff", ""},
		{"bad continuation at the end", "text/html", "caf\xe2\x41", ""},
		{"bad byte early", "text/html", "caf\xe9 and more", ""},
		{"lone continuation", "text/html", "x\x80", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CharsetOf(tt.contentType, []byte(tt.body)); got != tt.want {
				t.Errorf("CharsetOf(%q, %q) = %q, want %q", tt.contentType, tt.body, got, tt.want)
			}
		})
	}
}

func TestEmptyPages(t *testing.T) {
	for _, body := range []string{"", "   ", "\n"} {
		if title, text := PageText([]byte(body), "https://site.test/", ""); title != "" || text != "" {
			t.Errorf("PageText(%q) = (%q, %q)", body, title, text)
		}
	}
	if got := LinkCount(nil); got != 0 {
		t.Errorf("LinkCount(nil) = %d", got)
	}
}
