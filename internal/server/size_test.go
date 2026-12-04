package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vbassov/sharp-search-go/internal/fetch"
)

func longPage(n int) map[string]fetch.Page {
	return map[string]fetch.Page{
		"https://long.example/a b": {URL: "https://long.example/a%20b", Title: "Long", Text: strings.Repeat("x", n)},
	}
}

func TestMaxChars(t *testing.T) {
	fakeFetch(t, longPage(300000))
	a := newApp(&fakeSearch{}, Options{})
	const u = `"url":"https://long.example/a b"`

	// The default is 40,000 characters.
	def := ask(t, a, "fetch", `{`+u+`}`).text()
	if !strings.Contains(def, "[Characters 0-40000 of 300000. Use offset=40000 to continue]") {
		t.Errorf("default: ...%q", def[len(def)-90:])
	}
	// A smaller and a larger size, and the offset it asks for.
	small := ask(t, a, "fetch", `{`+u+`,"max_chars":1000}`).text()
	if !strings.Contains(small, "[Characters 0-1000 of 300000. Use offset=1000 to continue]") {
		t.Errorf("small: ...%q", small[len(small)-90:])
	}
	big := ask(t, a, "fetch", `{`+u+`,"max_chars":150000}`).text()
	if !strings.Contains(big, "[Characters 0-150000 of 300000. Use offset=150000 to continue]") {
		t.Errorf("big: ...%q", big[len(big)-90:])
	}
	// Above the limit counts as the limit, and a size that is not positive as the default.
	if over := ask(t, a, "fetch", `{`+u+`,"max_chars":999999}`).text(); !strings.Contains(over, "0-200000 of 300000") {
		t.Errorf("over: ...%q", over[len(over)-90:])
	}
	for _, size := range []string{"0", "-5", `"many"`} {
		if got := ask(t, a, "fetch", `{`+u+`,"max_chars":`+size+`}`).text(); !strings.Contains(got, "0-40000 of 300000") {
			t.Errorf("max_chars %s: ...%q", size, got[len(got)-90:])
		}
	}
	// The next chunk may have another size than the first.
	rest := ask(t, a, "fetch", `{`+u+`,"offset":150000,"max_chars":50}`).text()
	if rest != strings.Repeat("x", 50)+"\n\n[Characters 150000-150050 of 300000. Use offset=150050 to continue]" {
		t.Errorf("rest: %q", rest)
	}
}

func TestSaveDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pages")
	fakeFetch(t, longPage(100000))
	a := newApp(&fakeSearch{}, Options{SaveDir: dir})

	first := ask(t, a, "fetch", `{"url":"https://long.example/a b"}`).text()
	const marker = "[The whole text is saved in "
	i := strings.Index(first, marker)
	if i < 0 {
		t.Fatalf("no path in the answer: ...%q", first[len(first)-120:])
	}
	path := strings.TrimSuffix(first[i+len(marker):], "]")
	if filepath.Dir(path) != mustAbs(dir) || !savedName.MatchString(filepath.Base(path)) {
		t.Errorf("path %q is not a saved name in %q", path, dir)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# Long\nhttps://long.example/a%20b\n\n" + strings.Repeat("x", 100000) + "\n"; string(saved) != want {
		t.Errorf("saved file has %d bytes, want %d", len(saved), len(want))
	}
	// Later chunks say the same path. The last one has nothing left to say.
	if second := ask(t, a, "fetch", `{"url":"https://long.example/a b","offset":40000}`).text(); !strings.Contains(second, path) {
		t.Errorf("second chunk has no path: ...%q", second[len(second)-120:])
	}
	if last := ask(t, a, "fetch", `{"url":"https://long.example/a b","offset":80000}`).text(); strings.Contains(last, marker) {
		t.Errorf("the last chunk mentions the file: %q", last[len(last)-120:])
	}
	// A page that fits in one answer is not saved.
	fakeFetch(t, map[string]fetch.Page{"https://short.example/": {URL: "https://short.example/", Text: "short"}})
	if got := ask(t, a, "fetch", `{"url":"https://short.example/"}`).text(); strings.Contains(got, marker) {
		t.Errorf("a short page was saved: %q", got)
	}
	// Nor is one that max_chars lets through in one piece.
	fakeFetch(t, longPage(100000))
	if got := ask(t, newApp(&fakeSearch{}, Options{SaveDir: dir}), "fetch", `{"url":"https://long.example/a b","max_chars":150000}`).text(); strings.Contains(got, marker) {
		t.Errorf("a page that fit was saved")
	}
	// Without a folder nothing is written.
	if got := ask(t, newApp(&fakeSearch{}, Options{}), "fetch", `{"url":"https://long.example/a b"}`).text(); strings.Contains(got, marker) {
		t.Errorf("saved without a folder: ...%q", got[len(got)-120:])
	}
}

func TestSaveDirKeepsViewsApart(t *testing.T) {
	dir := t.TempDir()
	html := `<html><body><div id="d">` + strings.Repeat("y", 100) + `</div><p>` + strings.Repeat("z", 100) + `</p></body></html>`
	fakeFetch(t, map[string]fetch.Page{"https://v.example/": {URL: "https://v.example/", Text: strings.Repeat("w", 500), HTML: []byte(html), Charset: "utf-8"}})
	a := newApp(&fakeSearch{}, Options{SaveDir: dir})
	ask(t, a, "fetch", `{"url":"https://v.example/","max_chars":100}`)
	ask(t, a, "fetch", `{"url":"https://v.example/","select":"p","max_chars":50}`)
	files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	if len(files) != 2 {
		t.Fatalf("%d files, want one per view: %v", len(files), files)
	}
}

func TestRemoveOldPages(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "site.example-0123456789.md")
	fresh := filepath.Join(dir, "site.example-abcdef0123.md")
	other := filepath.Join(dir, "notes.txt") // not ours: never deleted
	for _, f := range []string{old, fresh, other} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-48 * time.Hour)
	for _, f := range []string{old, other} {
		if err := os.Chtimes(f, past, past); err != nil {
			t.Fatal(err)
		}
	}
	removeOldPages(dir, savedMaxAge)
	if _, err := os.Stat(old); err == nil {
		t.Error("the old page was kept")
	}
	for _, f := range []string{fresh, other} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s was deleted", filepath.Base(f))
		}
	}
}

func TestSavedHost(t *testing.T) {
	for address, want := range map[string]string{
		"https://WWW.Example.com/x": "www.example.com",
		"https://[::1]:8080/":       "--1", // no colon or bracket in a file name
		"not a url":                 "page",
		"":                          "page",
	} {
		if got := savedHost(address); got != want {
			t.Errorf("savedHost(%q) = %q, want %q", address, got, want)
		}
	}
	if got := savedHost("https://" + strings.Repeat("a", 200) + ".example/"); len(got) != 60 {
		t.Errorf("long host is %d characters", len(got))
	}
}

func TestSaveTo(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pages")
	other := t.TempDir()
	fakeFetch(t, map[string]fetch.Page{"https://s.example/": {URL: "https://s.example/", Title: "S", Text: "short text"}})
	a := newApp(&fakeSearch{}, Options{SaveDir: dir})
	const marker = "[The whole text is saved in "
	const content = "# S\nhttps://s.example/\n\nshort text\n"
	call := func(a *app, saveTo string) string {
		return ask(t, a, "fetch", `{"url":"https://s.example/","save_to":`+jsonString(saveTo)+`}`).text()
	}
	check := func(path string) {
		t.Helper()
		if data, err := os.ReadFile(path); err != nil || string(data) != content {
			t.Errorf("file %s: %q, %v", path, data, err)
		}
	}

	// A name goes to the save folder, with .md added, even for a page that fits in one answer.
	got := call(a, "ley-20000")
	want := filepath.Join(mustAbs(dir), "ley-20000.md")
	if !strings.HasSuffix(got, marker+want+"]") {
		t.Errorf("name: %q", got)
	}
	check(want)

	// A full path goes where the agent says, in any folder, with any name; the folders are made.
	for _, path := range []string{
		filepath.Join(other, "notes.txt"),
		filepath.Join(other, "docs", "laws", "20000.md"),
		filepath.Join(other, ".hidden", "page.md"),
		filepath.Join(other, "run.ps1"),
	} {
		if got := call(a, path); !strings.HasSuffix(got, marker+path+"]") {
			t.Errorf("path %q: %q", path, got)
		}
		check(path)
	}
	// A path with no extension gets .md, and a relative path with folders is inside the save folder.
	if got := call(a, filepath.Join(other, "bare")); !strings.HasSuffix(got, marker+filepath.Join(other, "bare.md")+"]") {
		t.Errorf("bare: %q", got)
	}
	nested := filepath.Join(mustAbs(dir), "a", "b.md")
	if got := call(a, filepath.Join("a", "b.md")); !strings.HasSuffix(got, marker+nested+"]") {
		t.Errorf("relative path: %q", got)
	}
	check(nested)

	// The one thing it will not do is replace a file: the page is still returned, with the reason.
	again := call(a, "ley-20000")
	if !strings.Contains(again, "short text") || !strings.Contains(again, "[Not saved: that file already exists; use another name]") || strings.Contains(again, marker) {
		t.Errorf("second save: %q", again)
	}
	check(want)

	// No save_to means no save. A name needs a save folder, and a full path does not.
	if got := call(a, ""); strings.Contains(got, marker) || strings.Contains(got, "Not saved") {
		t.Errorf("empty save_to: %q", got)
	}
	bare := newApp(&fakeSearch{}, Options{})
	if got := call(bare, "x"); !strings.Contains(got, "[Not saved: this server has no save folder: give a full path]") {
		t.Errorf("no folder: %q", got)
	}
	free := filepath.Join(other, "no-folder-needed.md")
	if got := call(bare, free); !strings.HasSuffix(got, marker+free+"]") {
		t.Errorf("full path without a save folder: %q", got)
	}
	check(free)
}

func jsonString(s string) string {
	out, _ := json.Marshal(s)
	return string(out)
}
