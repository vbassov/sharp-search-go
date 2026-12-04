package server

import (
	"strings"
	"testing"

	"github.com/vbassov/sharp-search-go/internal/fetch"
)

const viewHTML = `<html><head><title>T</title></head><body><nav><a href="/menu">Menu</a></nav>` +
	`<main><div id="x"><p>wanted <a href="/a">A</a></p></div><div id="y"><p>other</p></div></main></body></html>`

func TestSelectAndLinks(t *testing.T) {
	loads := fakeFetch(t, map[string]fetch.Page{
		"https://v.example/":   {URL: "https://v.example/", Title: "V", Text: "whole page", HTML: []byte(viewHTML), Charset: "utf-8"},
		"https://pdf.example/": {URL: "https://pdf.example/", Text: "text only"},
	})
	a := newApp(&fakeSearch{}, Options{})

	sel := ask(t, a, "fetch", `{"url":"https://v.example/","select":"#x"}`).text()
	if want := "# V\nhttps://v.example/\n\nwanted [A](https://v.example/a)"; sel != want {
		t.Errorf("select: %q", sel)
	}
	links := ask(t, a, "fetch", `{"url":"https://v.example/","links":true}`).text()
	if want := "# V\nhttps://v.example/\n\n- [Menu](https://v.example/menu)\n- [A](https://v.example/a)"; links != want {
		t.Errorf("links: %q", links)
	}
	both := ask(t, a, "fetch", `{"url":"https://v.example/","select":"#y","links":true}`).text()
	if both != "# V\nhttps://v.example/\n\n(the page has no text)" {
		t.Errorf("select and links on a div without links: %q", both)
	}
	none := ask(t, a, "fetch", `{"url":"https://v.example/","select":"table"}`).text()
	if !strings.HasSuffix(none, `(no element matches "table")`) {
		t.Errorf("no match: %q", none)
	}
	if whole := ask(t, a, "fetch", `{"url":"https://v.example/"}`).text(); !strings.Contains(whole, "whole page") {
		t.Errorf("whole page: %q", whole)
	}

	bad := ask(t, a, "fetch", `{"url":"https://v.example/","select":"a[["}`)
	if !bad.IsError || !strings.Contains(bad.text(), "invalid CSS selector") {
		t.Errorf("bad selector: %+v", bad)
	}
	notHTML := ask(t, a, "fetch", `{"url":"https://pdf.example/","links":true}`)
	if !notHTML.IsError || !strings.Contains(notHTML.text(), "HTML") {
		t.Errorf("not HTML: %+v", notHTML)
	}
	if len(*loads) == 0 {
		t.Error("nothing was fetched")
	}
}

// A long selection is chunked, and the next chunks come from the view kept, not from the whole page.
func TestSelectChunks(t *testing.T) {
	body := `<html><body><div id="big">` + strings.Repeat("a", 40010) + `</div><p>other</p></body></html>`
	fakeFetch(t, map[string]fetch.Page{
		"https://big.example/": {URL: "https://big.example/", Text: "whole", HTML: []byte(body), Charset: "utf-8"},
	})
	a := newApp(&fakeSearch{}, Options{})
	first := ask(t, a, "fetch", `{"url":"https://big.example/","select":"#big"}`).text()
	rest := ask(t, a, "fetch", `{"url":"https://big.example/","select":"#big","offset":40000}`).text()
	if !strings.Contains(first, "Use offset=40000 to continue") || rest != strings.Repeat("a", 10) {
		t.Errorf("first ends %q, rest %q", first[len(first)-70:], rest)
	}
	// The whole page was not kept under the same key.
	if whole := ask(t, a, "fetch", `{"url":"https://big.example/","offset":40000}`).text(); whole != "(offset is past the end of the page)" {
		t.Errorf("whole page offset: %q", whole)
	}
}
