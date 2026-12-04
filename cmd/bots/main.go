// Command bots is an online test of fetch against bot detection, the port of tests/bots.py.
//
// It fetches pages from sites that use known bot-detection systems, then prints the ones that
// failed and a score. A page passes if its text has a phrase from the page's own content, which a
// block page doesn't have. Sites also judge the IP address, so the score differs between networks
// and runs.
//
// Usage: go run ./cmd/bots [-workers 5] [-scripts] [-no-fallbacks] [-only Name]
//
// A solver run needs the binary itself as the child process, so build it first:
// go build -o bots.exe ./cmd/bots, and give main a chance to start the child (see below).
package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/vbassov/sharp-search-go/internal/challenge"
	"github.com/vbassov/sharp-search-go/internal/fetch"
)

const maxReason = 76

type site struct{ url, phrase string }

type system struct {
	name  string
	sites []site
}

// The URL and a phrase from the page's content, by the bot-detection system that answers a plain curl.
var systems = []system{
	{"Cloudflare", []site{
		{"https://stackoverflow.com/questions/11227809/why-is-processing-a-sorted-array-faster-than-processing-an-unsorted-array", "branch prediction"},
		{"https://www.npmjs.com/package/react", "JavaScript library"},
		{"https://www.glassdoor.com/Overview/Working-at-Google-EI_IE9079.11,17.htm", "Google"},
		{"https://www.crunchbase.com/organization/anthropic", "Anthropic"},
		{"https://www.economist.com/the-world-in-brief", "world in brief"},
		{"https://www.scrapingcourse.com/cloudflare-challenge", "You bypassed the Cloudflare challenge"},
		{"https://www.indeed.com/jobs?q=python+developer", "Python Developer"},
		{"https://medium.com/tag/programming", "Programming"},
		{"https://genius.com/Queen-bohemian-rhapsody-lyrics", "Galileo"},
		{"https://www.coinbase.com/price/bitcoin", "About Bitcoin"},
		{"https://www.trovaprezzi.it/prezzo_ferramenta_scheda_caldaia_baxi.aspx", "Baxi"},
		{"https://www.idealista.it/", "appartamenti"},
		{"https://www.researchgate.net/topic/Machine-Learning", "Machine Learning"},
		{"https://www.quora.com/What-is-Python", "programming language"},
		{"https://www.mediaworld.it/", "Elettrodomestici"},
		{"https://www.manomano.it/", "fai da te"},
	}},
	{"Akamai", []site{
		{"https://www.nike.com/w/mens-shoes-nik1zy7ok", "Sneakers"},
		{"https://www.adidas.com/us/men-shoes", "Shoes"},
		{"https://www.homedepot.com/b/Tools-Power-Tools/N-5yc1vZc298", "Power Tools"},
		{"https://www.ebay.com/sch/i.html?_nkw=lego", "LEGO"},
		{"https://www.delta.com/us/en/flight-deals/overview", "Flight Deals"},
		{"https://www.washingtonpost.com/technology/", "Technology"},
		{"https://www.sec.gov/cgi-bin/browse-edgar?action=getcompany&CIK=0000320193&type=10-K", "Apple Inc"},
		{"https://www.idealo.it/", "Confronta"},
	}},
	{"DataDome", []site{
		{"https://www.leboncoin.fr/recherche?text=velo", "Annonces"},
		{"https://www.nytimes.com/section/technology", "Technology"},
		{"https://www.thefork.com/restaurants/paris-c415144", "restaurant"},
		{"https://www.etsy.com/search?q=ceramic+mug", "mug"},
		{"https://www.tripadvisor.com/Tourism-g187791-Rome_Lazio-Vacations.html", "Rome"},
		{"https://www.yelp.com/search?find_desc=pizza&find_loc=New+York%2C+NY", "Pizza"},
		{"https://www.reuters.com/technology/", "Technology"},
		{"https://www.g2.com/products/slack/reviews", "Slack"},
		{"https://www.subito.it/annunci-italia/vendita/usato/?q=caldaia", "annunci"},
		{"https://www.leroymerlin.it/", "Giardino"},
		{"https://www.immobiliare.it/vendita-case/roma/", "Roma"},
	}},
	{"PerimeterX", []site{
		{"https://www.zillow.com/seattle-wa/", "Homes For Sale"},
		{"https://www.walmart.com/search?q=lego", "LEGO"},
		{"https://www.fiverr.com/search/gigs?query=logo+design", "logo design"},
		{"https://www.bloomberg.com/quote/AAPL:US", "Apple"},
		{"https://seekingalpha.com/symbol/AAPL", "Apple"},
		{"https://www.skyscanner.net/flights-to/rome/cheap-flights-to-rome.html", "Flights to Rome"},
	}},
	{"Kasada", []site{
		{"https://arcteryx.com/us/en/c/mens/shell-jackets", "Jacket"},
		{"https://www.realestate.com.au/buy/in-sydney,+nsw+2000/list-1", "Sydney"},
		{"https://www.chewy.com/b/dog-food-332", "Dog Food"},
	}},
	{"AWS WAF", []site{
		{"https://www.imdb.com/title/tt0111161/", "Shawshank"},
		{"https://www.trustpilot.com/review/www.amazon.com", "TrustScore"},
		{"https://www.redfin.com/city/16163/WA/Seattle", "Seattle"},
	}},
	{"Imperva", []site{
		{"https://www.pokemoncenter.com/category/plush", "Plush"},
		{"https://www.coles.com.au/browse/fruit-vegetables", "Fruit"},
	}},
	{"Anubis", []site{
		{"https://lore.kernel.org/lkml/", "PATCH"},
		{"https://sourceware.org/bugzilla/describecomponents.cgi?product=glibc", "libc"},
		{"https://trac.ffmpeg.org/wiki/Encode/H.264", "libx264"},
	}},
	{"Fastly", []site{
		{"https://www.jstor.org/subject/computerscience", "Computer Science"},
	}},
	{"In-house", []site{
		{"https://www.reddit.com/r/programming/", "/r/programming/comments/"},
		{"https://www.linkedin.com/company/microsoft", "followers"},
		{"https://www.amazon.com/s?k=mechanical+keyboard", "results for"},
		{"https://www.amazon.it/s?k=scheda+caldaia+baxi", "Baxi"},
		{"https://www.google.com/search?q=wikipedia", "wikipedia.org"},
		{"https://www.bing.com/search?q=wikipedia", "wikipedia.org"},
		{"https://duckduckgo.com/html/?q=wikipedia", "wikipedia.org"},
		{"https://www.expedia.com/Rome-Hotels.d179899.Travel-Guide-Hotels", "Rome"},
	}},
}

// failure is why the fetch failed, or "" if the page's text has the phrase.
func failure(opts fetch.Options, s site) string {
	page, err := fetch.Fetch(context.Background(), s.url, opts)
	if err != nil {
		reason := err.Error()
		if reason == "" {
			reason = fmt.Sprintf("%T", err)
		}
		return strings.TrimPrefix(reason, "could not load the page: ")
	}
	if strings.Contains(strings.ToLower(page.Text), strings.ToLower(s.phrase)) {
		return ""
	}
	if strings.TrimSpace(page.Text) == "" {
		return "empty page"
	}
	return fmt.Sprintf("got %q", strings.Join(strings.Fields(page.Text), " "))
}

func main() {
	// The solver runs the binary again as "<exe> __challenge".
	if len(os.Args) > 1 && os.Args[1] == "__challenge" {
		os.Exit(challenge.ChildMain())
	}
	workers := flag.Int("workers", 5, "pages fetched at the same time")
	scripts := flag.Bool("scripts", false, "run the scripts of JavaScript bot checks")
	noFallbacks := flag.Bool("no-fallbacks", false, "do not retry blocked pages as link previews")
	only := flag.String("only", "", "run only the system with this name")
	flag.Parse()
	opts := fetch.Options{Fallbacks: !*noFallbacks, Scripts: *scripts}

	var chosen []system
	total, widest := 0, 0
	for _, sys := range systems {
		if *only != "" && !strings.EqualFold(sys.name, *only) {
			continue
		}
		chosen = append(chosen, sys)
		total += len(sys.sites)
		widest = max(widest, len(sys.sites))
	}
	if total == 0 {
		fmt.Fprintln(os.Stderr, "no such system:", *only)
		os.Exit(2)
	}

	type result struct{ reason string }
	results := make([][]chan result, len(chosen))
	jobs := make(chan func(), total)
	for i, sys := range chosen {
		results[i] = make([]chan result, len(sys.sites))
		for j, s := range sys.sites {
			done := make(chan result, 1)
			results[i][j] = done
			jobs <- func() { done <- result{failure(opts, s)} }
		}
	}
	close(jobs)
	var wg sync.WaitGroup
	for range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				job()
			}
		}()
	}

	type miss struct{ system, host, reason string }
	var failed []miss
	fmt.Printf("Fetching %d pages behind bot detection\n\n", total)
	for i, sys := range chosen {
		fmt.Printf("  %-12s", sys.name)
		passed := 0
		for j, s := range sys.sites {
			r := <-results[i][j]
			if r.reason == "" {
				passed++
				fmt.Print("✓")
				continue
			}
			host := ""
			if u, err := url.Parse(s.url); err == nil {
				host = strings.TrimPrefix(u.Hostname(), "www.")
			}
			failed = append(failed, miss{sys.name, host, r.reason})
			fmt.Print("✗")
		}
		fmt.Printf("%s  %d/%d\n", strings.Repeat(" ", widest-len(sys.sites)), passed, len(sys.sites))
	}
	wg.Wait()
	if len(failed) > 0 {
		fmt.Printf("\nFailed (%d)\n\n", len(failed))
		for _, f := range failed {
			reason := f.reason
			if utf8.RuneCountInString(reason) > maxReason {
				reason = string([]rune(reason)[:maxReason-2]) + "…\""
			}
			fmt.Printf("  %-12s%-20s%s\n", f.system, f.host, reason)
		}
	}
	passed := total - len(failed)
	fmt.Printf("\nScore: %d/%d (%d%%)\n", passed, total, passed*100/total)
}
