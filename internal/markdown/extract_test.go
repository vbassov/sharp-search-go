package markdown

import (
	"reflect"
	"strings"
	"testing"
)

const sample = `<html><head><title>T</title></head><body>
<nav><a href="/home">Home</a> <a href="/about">About</a></nav>
<main>
  <article id="a1"><h2>First</h2><p>Hello <a href="/one">one</a> and <a href="https://other.example/x#frag">other</a>.</p></article>
  <article id="a2" class="post"><h2>Second</h2><p>Bye <a href="/one">again</a>.</p><div class="post"><p>nested</p></div></article>
</main>
<footer><a href="mailto:a@b.c">mail</a> <a href="javascript:void(0)">js</a> <a href="#top">top</a> <a href="/img"><img alt="x"></a></footer>
</body></html>`

func TestSelect(t *testing.T) {
	text, found, err := Select([]byte(sample), "https://site.example/dir/", "utf-8", "article h2")
	if err != nil || found != 2 || text != "## First\n\n## Second" {
		t.Errorf("h2: %q, %d, %v", text, found, err)
	}
	// The nested .post is inside the other match and is not repeated.
	text, found, _ = Select([]byte(sample), "https://site.example/dir/", "utf-8", ".post")
	if found != 1 || strings.Count(text, "nested") != 1 || !strings.HasPrefix(text, "## Second") {
		t.Errorf(".post: %q, %d", text, found)
	}
	// Links keep their absolute address.
	text, _, _ = Select([]byte(sample), "https://site.example/dir/", "utf-8", "#a1")
	if !strings.Contains(text, "[one](https://site.example/one)") {
		t.Errorf("#a1: %q", text)
	}
	if _, found, _ = Select([]byte(sample), "", "utf-8", "table.none"); found != 0 {
		t.Errorf("no match: %d", found)
	}
	if _, _, err = Select([]byte(sample), "", "utf-8", "a[["); err == nil || !strings.Contains(err.Error(), "invalid CSS selector") {
		t.Errorf("bad selector: %v", err)
	}
}

func TestLinks(t *testing.T) {
	got, err := Links([]byte(sample), "https://site.example/dir/", "utf-8", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []Link{
		{"Home", "https://site.example/home"},
		{"About", "https://site.example/about"},
		{"one", "https://site.example/one"},
		{"other", "https://other.example/x#frag"},
		{"", "https://site.example/img"},
	}
	// "#top" is the page itself, "mailto" and "javascript" are not pages, "/one" appears once.
	if !reflect.DeepEqual(got, want) {
		t.Errorf("links:\n got %v\nwant %v", got, want)
	}
	inArticle, _ := Links([]byte(sample), "https://site.example/dir/", "utf-8", "main")
	if len(inArticle) != 2 || inArticle[0].URL != "https://site.example/one" {
		t.Errorf("links in main: %v", inArticle)
	}
	// A selector that matches the link itself.
	self, _ := Links([]byte(sample), "https://site.example/dir/", "utf-8", `a[href="/about"]`)
	if len(self) != 1 || self[0].Text != "About" {
		t.Errorf("self: %v", self)
	}
	if _, err := Links([]byte(sample), "", "utf-8", "a[["); err == nil {
		t.Error("bad selector accepted")
	}
}

func TestFormatLinks(t *testing.T) {
	got := FormatLinks([]Link{{"A", "https://a.example/"}, {"", "https://b.example/"}})
	if want := "- [A](https://a.example/)\n- https://b.example/"; got != want {
		t.Errorf("got %q", got)
	}
}
