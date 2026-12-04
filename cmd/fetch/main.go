// Command fetch loads one page and prints it as JSON, like the Python `fetch.py <url>`.
//
// Usage: fetch [-chars N] [-no-fallbacks] <url>...
//
// With -chars N the text is cut to N characters, which is handy for a quick look.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/vbassov/sharp-search-go/internal/challenge"
	"github.com/vbassov/sharp-search-go/internal/fetch"
)

func main() {
	// The solver runs the binary again as "<exe> __challenge".
	if len(os.Args) > 1 && os.Args[1] == "__challenge" {
		os.Exit(challenge.ChildMain())
	}
	chars := flag.Int("chars", 0, "cut the text to this many characters (0 keeps all)")
	noFallbacks := flag.Bool("no-fallbacks", false, "do not retry blocked pages as link previews")
	scripts := flag.Bool("scripts", false, "run the scripts of JavaScript bot checks")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: fetch [-chars N] [-no-fallbacks] [-scripts] <url>...")
		os.Exit(2)
	}
	code := 0
	for _, address := range flag.Args() {
		page, err := fetch.Fetch(context.Background(), address, fetch.Options{Fallbacks: !*noFallbacks, Scripts: *scripts})
		if err != nil {
			fmt.Printf("%s\n  ERROR: %v\n\n", address, err)
			code = 1
			continue
		}
		if r := []rune(page.Text); *chars > 0 && len(r) > *chars {
			page.Text = string(r[:*chars]) + "…"
		}
		out, _ := json.MarshalIndent(page, "", " ")
		fmt.Printf("%s\n%s\n\n", address, out)
	}
	os.Exit(code)
}
