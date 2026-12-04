package markdown

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

// This file is not a port: the Python version has no way to read part of a page.

// Link is a link of a page.
type Link struct{ Text, URL string }

// Select returns the text of the elements of body that match the CSS selector, in document order,
// as PageText renders them. found is the number of elements that matched. An element inside another
// match is not repeated.
func Select(body []byte, base, charset, selector string) (text string, found int, err error) {
	sel, err := cascadia.Compile(selector)
	if err != nil {
		return "", 0, fmt.Errorf("invalid CSS selector: %v", err)
	}
	root := parse(body, charset)
	if root == nil {
		return "", 0, nil
	}
	placeStreamed(root)
	nodes := outermost(sel.MatchAll(root))
	parts := make([]string, 0, len(nodes))
	for _, node := range nodes {
		if part := textOf([]*html.Node{node}, base); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "\n\n"), len(nodes), nil
}

// Links returns the links of the elements of body that match the CSS selector, or of the whole page if
// the selector is empty. Only http and https links to other pages count, and each address appears once,
// at its first text. The menus are included: they are often what the caller wants.
func Links(body []byte, base, charset, selector string) ([]Link, error) {
	var sel cascadia.Selector
	if selector != "" {
		var err error
		if sel, err = cascadia.Compile(selector); err != nil {
			return nil, fmt.Errorf("invalid CSS selector: %v", err)
		}
	}
	root := parse(body, charset)
	if root == nil {
		return nil, nil
	}
	placeStreamed(root)
	scopes := []*html.Node{root}
	if sel != nil {
		scopes = outermost(sel.MatchAll(root))
	}
	var links []Link
	seen := map[string]int{}
	for _, scope := range scopes {
		for _, a := range append(selfIfLink(scope), descendants(scope, "a")...) {
			href, ok := attr(a, "href")
			if !ok {
				continue
			}
			href, joined := urlJoin(base, href)
			// As in render, a link to the page itself (an anchor) is not a link to another page.
			if !joined || !hasAnyPrefix(href, "http://", "https://") || urlDefrag(href) == urlDefrag(base) || utf8.RuneCountInString(href) > maxAddress {
				continue
			}
			var label strings.Builder
			textContent(a, &label)
			text := strings.TrimFunc(inline(label.String()), isSpace)
			if text == "" {
				text, _ = attr(a, "aria-label")
			}
			if text == "" {
				text, _ = attr(a, "title")
			}
			text = strings.TrimFunc(inline(text), isSpace)
			if i, dup := seen[href]; dup {
				if links[i].Text == "" {
					links[i].Text = text
				}
				continue
			}
			seen[href] = len(links)
			links = append(links, Link{Text: text, URL: href})
		}
	}
	return links, nil
}

// FormatLinks lists the links as Markdown.
func FormatLinks(links []Link) string {
	lines := make([]string, len(links))
	for i, l := range links {
		if l.Text == "" {
			lines[i] = "- " + l.URL
		} else {
			lines[i] = "- [" + l.Text + "](" + l.URL + ")"
		}
	}
	return strings.Join(lines, "\n")
}

// outermost drops the nodes that are inside another node of the list.
func outermost(nodes []*html.Node) []*html.Node {
	in := make(map[*html.Node]bool, len(nodes))
	for _, n := range nodes {
		in[n] = true
	}
	kept := nodes[:0:0]
	for _, n := range nodes {
		inside := false
		for p := n.Parent; p != nil; p = p.Parent {
			if in[p] {
				inside = true
				break
			}
		}
		if !inside {
			kept = append(kept, n)
		}
	}
	return kept
}

// descendants returns the elements called tag inside node, in document order.
func descendants(node *html.Node, tag string) []*html.Node {
	var found []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.Data == tag {
				found = append(found, c)
			}
			walk(c)
		}
	}
	walk(node)
	return found
}

// selfIfLink returns node if it is a link itself, as a slice. A selector like "a.button" matches the
// link and not an element around it.
func selfIfLink(node *html.Node) []*html.Node {
	if node.Type == html.ElementNode && node.Data == "a" {
		return []*html.Node{node}
	}
	return nil
}
