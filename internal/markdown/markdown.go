// Package markdown turns an HTML page into the Markdown-like text that fetch returns.
// It is a port of render, text_of, page_text, links and charset_of in the Python src/fetch.py.
package markdown

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const maxAddress = 500

var (
	dropped = setOf("script", "style", "noscript", "svg", "canvas", "iframe", "object", "head", "nav", "footer", "aside", "button", "select", "textarea")
	// Elements whose role marks them as page furniture.
	droppedRoles = setOf("navigation", "banner", "contentinfo", "complementary", "search", "dialog")
	headings     = setOf("h1", "h2", "h3", "h4", "h5", "h6")
	blocks       = setOf(
		"address", "article", "blockquote", "details", "div", "dl", "dd", "dt", "fieldset", "figcaption", "figure", "form", "header", "hr",
		"main", "ol", "p", "section", "summary", "table", "ul",
	)

	// React's streaming SSR moves late content into place with $RC(boundary, content) and
	// $RS(segment, placeholder).
	streamed = regexp.MustCompile(`\$(RC|RS)\("([^"]+)","([^"]+)"\)`)

	manyNewlines = regexp.MustCompile(`\n{3,}`)
	charsetNamed = regexp.MustCompile(`(?i)charset\s*=\s*["']?([\w-]+)["']?`)
)

// PageText converts an HTML document to text. base resolves relative links. charset is a charset
// name from CharsetOf, or "" to let the HTML charset rules decide.
func PageText(body []byte, base, charset string) (title, text string) {
	root := parse(body, charset)
	if root == nil {
		return "", ""
	}
	if found := firstElement(root, "title"); found != nil && found.FirstChild != nil && found.FirstChild.Type == html.TextNode {
		title = found.FirstChild.Data
	}
	placeStreamed(root)
	text = textOf([]*html.Node{root}, base)
	mains := elements(root, "main")
	if len(mains) == 0 {
		mains = elements(root, "article")
	}
	if len(mains) == 1 {
		if main := textOf(mains, base); utf8.RuneCountInString(main)*2 > utf8.RuneCountInString(text) {
			text = main
		}
	}
	return strings.TrimFunc(inline(title), isSpace), text
}

// LinkCount counts the links that lead to other pages, menus included. A bot check has next to none.
func LinkCount(body []byte) int {
	root := parse(body, "")
	if root == nil {
		return 0
	}
	count := 0
	for _, a := range elements(root, "a") {
		href, _ := attr(a, "href")
		href = strings.ToLower(strings.TrimFunc(href, isSpace))
		if href != "" && !hasAnyPrefix(href, "#", "javascript:", "mailto:", "tel:") {
			count++
		}
	}
	return count
}

// CharsetOf returns the charset to decode body with, or "" to let the detection decide.
// contentType is the Content-Type header value.
func CharsetOf(contentType string, body []byte) string {
	if match := charsetNamed.FindStringSubmatch(contentType); match != nil {
		if known, name := charset.Lookup(match[1]); known != nil {
			return name
		}
	}
	// Truncating at the size limit may have split the last character.
	if validUTF8UntilEnd(body) {
		return "utf-8"
	}
	return ""
}

// MARK: Text

// isSpace is Python's str.isspace, which the re module's \s and str.strip use. unicode.IsSpace
// lacks the four separator controls.
func isSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// droppedChar is true for the characters that libxml2 leaves out of the text of a page: the control
// characters that XML doesn't allow, and U+FFFE and U+FFFF. The HTML5 parser keeps them.
func droppedChar(r rune) bool {
	return (r < 0x20 && r != 0 && r != '\t' && r != '\n' && r != '\r') || r == 0xfffe || r == 0xffff
}

// inline collapses every run of whitespace to one space.
func inline(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	space := false
	for _, r := range text {
		if droppedChar(r) {
			continue
		}
		if isSpace(r) {
			if !space {
				out.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		out.WriteRune(r)
	}
	return out.String()
}

func hasAnyPrefix(text string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func attr(node *html.Node, key string) (string, bool) {
	for _, a := range node.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// textContent is lxml's text_content: the text of all descendants, comments left out.
func textContent(node *html.Node, out *strings.Builder) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		switch child.Type {
		case html.TextNode:
			for _, r := range child.Data {
				if !droppedChar(r) {
					out.WriteRune(r)
				}
			}
		case html.ElementNode:
			textContent(child, out)
		}
	}
}

// render appends the text of node and everything inside it. Text is the data of the text
// nodes, which are what lxml calls text and tail.
func render(node *html.Node, base string, out *[]string) {
	if node.Type != html.ElementNode {
		return
	}
	tag := node.Data
	if role, ok := attr(node, "role"); ok && droppedRoles[role] {
		return
	}
	if _, hidden := attr(node, "hidden"); dropped[tag] || hidden {
		return
	}
	if aria, _ := attr(node, "aria-hidden"); aria == "true" {
		return
	}
	// Streamed pages put content in <template>, but one with only text holds data, like a site's settings as JSON.
	if tag == "template" && lxmlLen(node) == 0 {
		return
	}
	if tag == "pre" {
		var code strings.Builder
		textContent(node, &code)
		*out = append(*out, "\n\n```\n"+strings.Trim(code.String(), "\n")+"\n```\n\n")
		return
	}
	switch {
	case tag == "br":
		*out = append(*out, "\n")
	case blocks[tag]:
		*out = append(*out, "\n\n")
	case headings[tag]:
		*out = append(*out, "\n\n"+strings.Repeat("#", int(tag[1]-'0'))+" ")
	case tag == "li":
		*out = append(*out, "\n- ")
	case tag == "tr":
		*out = append(*out, "\n")
	case tag == "td" || tag == "th":
		*out = append(*out, " | ")
	}

	start := len(*out)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		switch child.Type {
		case html.TextNode:
			*out = append(*out, inline(child.Data))
		case html.ElementNode:
			render(child, base, out)
		}
	}
	if tag == "a" {
		href, _ := attr(node, "href")
		href, joined := urlJoin(base, href)
		label := strings.TrimFunc(strings.Join((*out)[start:], ""), isSpace)
		if joined && label != "" && hasAnyPrefix(href, "http://", "https://") && urlDefrag(href) != urlDefrag(base) && utf8.RuneCountInString(href) <= maxAddress {
			*out = append((*out)[:start], "["+label+"]("+href+")")
		}
	}

	if blocks[tag] || headings[tag] {
		*out = append(*out, "\n\n")
	}
}

// lxmlLen is len(element) in lxml, which counts the child elements and comments.
func lxmlLen(node *html.Node) int {
	count := 0
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode || child.Type == html.CommentNode {
			count++
		}
	}
	return count
}

func textOf(nodes []*html.Node, base string) string {
	var out []string
	for _, node := range nodes {
		render(node, base, &out)
	}
	lines := strings.Split(strings.Join(out, ""), "\n")
	code := false
	for i, line := range lines {
		if strings.TrimFunc(line, isSpace) == "```" {
			line, code = "```", !code
		}
		if code {
			lines[i] = strings.TrimRightFunc(line, isSpace)
		} else {
			lines[i] = strings.TrimFunc(line, isSpace)
		}
	}
	return strings.TrimFunc(manyNewlines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"), isSpace)
}

// MARK: Streamed content

// parentOf is lxml's getparent: the document is not a parent, so the root has none.
func parentOf(node *html.Node) *html.Node {
	if node.Parent == nil || node.Parent.Type == html.DocumentNode {
		return nil
	}
	return node.Parent
}

func contains(ancestor, node *html.Node) bool {
	for ; node != nil; node = node.Parent {
		if node == ancestor {
			return true
		}
	}
	return false
}

// moveIntoPlace puts what is inside source before anchor and removes source. lxml keeps text in
// two places, a tail and a parent's text, and joins them; here, adjacent text nodes are joined.
func moveIntoPlace(source, anchor *html.Node) {
	for source.FirstChild != nil {
		child := source.FirstChild
		source.RemoveChild(child)
		if previous := anchor.PrevSibling; child.Type == html.TextNode && previous != nil && previous.Type == html.TextNode {
			previous.Data += child.Data
			continue
		}
		anchor.Parent.InsertBefore(child, anchor)
	}
	dropTree(source)
}

// dropTree removes node and what is inside it, and keeps the text that follows it.
func dropTree(node *html.Node) {
	parent, previous, next := node.Parent, node.PrevSibling, node.NextSibling
	parent.RemoveChild(node)
	if previous != nil && next != nil && previous.Type == html.TextNode && next.Type == html.TextNode {
		previous.Data += next.Data
		parent.RemoveChild(next)
	}
}

// removeWithText removes node and the text that follows it, like lxml's remove.
func removeWithText(node *html.Node) {
	parent := node.Parent
	if next := node.NextSibling; next != nil && next.Type == html.TextNode {
		parent.RemoveChild(next)
	}
	parent.RemoveChild(node)
}

func placeStreamed(root *html.Node) {
	var nodes []*html.Node
	var collect func(*html.Node)
	collect = func(node *html.Node) {
		nodes = append(nodes, node)
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			collect(child)
		}
	}
	collect(root)

	found := map[string]*html.Node{}
	for _, node := range nodes {
		if id, _ := attr(node, "id"); node.Type == html.ElementNode && id != "" {
			found[id] = node
		}
	}
	for _, script := range nodes {
		if script.Type != html.ElementNode || script.Data != "script" {
			continue
		}
		text := ""
		if first := script.FirstChild; first != nil && first.Type == html.TextNode {
			text = first.Data
		}
		for _, call := range streamed.FindAllStringSubmatch(text, -1) {
			rs := call[1] == "RS"
			moved, there := found[call[3]], found[call[2]]
			if rs {
				moved, there = there, moved
			}
			if moved == nil || there == nil || parentOf(moved) == nil || parentOf(there) == nil || contains(moved, there) {
				continue
			}
			if rs {
				moveIntoPlace(moved, there)
				dropTree(there)
				continue
			}
			// The loading fallback runs up to the matching <!--/$--> comment.
			loading, depth := []*html.Node{there}, 0
			var end *html.Node
			for node := there.NextSibling; node != nil; node = node.NextSibling {
				if node.Type == html.TextNode {
					continue
				}
				if node.Type == html.CommentNode {
					if node.Data == "/$" && depth == 0 {
						end = node
						break
					}
					switch node.Data {
					case "$", "$?", "$!":
						depth++
					case "/$":
						depth--
					}
				}
				loading = append(loading, node)
			}
			if end == nil || contains(moved, end) {
				continue
			}
			for _, node := range loading {
				removeWithText(node)
			}
			if moved.Parent != nil {
				moveIntoPlace(moved, end)
			}
		}
	}
}

// MARK: Parsing

func firstElement(root *html.Node, tag string) *html.Node {
	if root.Type == html.ElementNode && root.Data == tag {
		return root
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if found := firstElement(child, tag); found != nil {
			return found
		}
	}
	return nil
}

// elements returns the elements named tag, in document order.
func elements(root *html.Node, tag string) []*html.Node {
	var found []*html.Node
	if root.Type == html.ElementNode && root.Data == tag {
		found = append(found, root)
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		found = append(found, elements(child, tag)...)
	}
	return found
}

// parse returns the html element, with everything that follows </html> inside it. lxml gives
// that content as extra roots, which render the same way.
func parse(body []byte, charsetName string) *html.Node {
	document, err := html.Parse(strings.NewReader(decode(body, charsetName)))
	if err != nil {
		return nil
	}
	for child := document.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode {
			return child
		}
	}
	return nil
}

// decode returns body as UTF-8. A name charset doesn't know gets the HTML charset rules, which
// look for a byte order mark and a <meta> tag and then guess.
func decode(body []byte, charsetName string) string {
	known, name := charset.Lookup(charsetName)
	if known == nil {
		known, name, _ = charset.DetermineEncoding(body, "")
	}
	var text string
	if name == "utf-8" {
		text = decodeUTF8(body)
	} else if decoded, err := known.NewDecoder().Bytes(body); err == nil {
		text = string(decoded)
	} else {
		text = decodeUTF8(body)
	}
	return strings.TrimPrefix(text, string(rune(0xfeff)))
}

// decodeUTF8 is Python's decode("utf-8", errors="replace"): one U+FFFD for each maximal piece of
// an ill-formed sequence, where a plain loop over the string gives one for each byte.
func decodeUTF8(body []byte) string {
	if utf8.Valid(body) {
		return string(body)
	}
	var out strings.Builder
	for i := 0; i < len(body); {
		r, size := utf8.DecodeRune(body[i:])
		if r == utf8.RuneError && size == 1 {
			out.WriteRune(utf8.RuneError)
			i += illFormedLen(body[i:])
			continue
		}
		out.Write(body[i : i+size])
		i += size
	}
	return out.String()
}

// illFormedLen is the length of the longest start of a well-formed sequence at the beginning of
// p, at least 1.
func illFormedLen(p []byte) int {
	lo, hi := byte(0x80), byte(0xbf)
	var follow int
	switch c := p[0]; {
	case c >= 0xc2 && c <= 0xdf:
		follow = 1
	case c == 0xe0:
		follow, lo = 2, 0xa0
	case c == 0xed:
		follow, hi = 2, 0x9f
	case c >= 0xe1 && c <= 0xef:
		follow = 2
	case c == 0xf0:
		follow, lo = 3, 0x90
	case c == 0xf4:
		follow, hi = 3, 0x8f
	case c >= 0xf1 && c <= 0xf3:
		follow = 3
	default:
		return 1
	}
	n := 1
	for ; follow > 0 && n < len(p) && p[n] >= lo && p[n] <= hi; follow-- {
		n++
		lo, hi = 0x80, 0xbf
	}
	return n
}

// validUTF8UntilEnd reports whether body is valid UTF-8, allowing a character cut off at the end.
func validUTF8UntilEnd(body []byte) bool {
	for i := 0; i < len(body); {
		r, size := utf8.DecodeRune(body[i:])
		if r == utf8.RuneError && size == 1 {
			return !utf8.FullRune(body[i:])
		}
		i += size
	}
	return true
}
