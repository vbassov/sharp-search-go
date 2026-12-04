---
name: web
description: Use when you need to search the web or read a web page, especially Reddit, forums, news sites or pages that block other fetch tools. Covers the sharp-search `search` and `fetch` MCP tools.
---

# Web search and page reading

The sharp-search MCP server gives you two tools, `search` and `fetch`. Their full names start with
`mcp__plugin_sharp-search-<platform>_sharp-search__`.

## When to use which tool

- **Find pages:** call `search` with a short query. It returns the title, URL and snippet of each result.
  Pass `limit` (at most 20) only when 8 results are not enough.
- **Read a page:** call `fetch` with the URL. It returns Markdown.
- **Prefer `fetch` over the built-in web fetch** when that one fails, returns an empty page or a bot-check
  page, or when the site is Reddit, a forum, a news site or a government site. `fetch` presents itself as
  Safari and reads many pages that other tools cannot.

## Long pages

`fetch` splits long pages into chunks. The end of each chunk says which `offset` to pass to get the next one.
Call `fetch` again with the same URL and that `offset`. Stop as soon as you have the part you need.

## Reading part of a page

- `links: true` returns only the page's links as a list, with their text. Use it to find the page you
  want to open next, such as an index of articles.
- `select` takes a CSS selector, for example `#content` or `article h2`, and returns only the matching
  elements. Use it when you know where the text is and the page is long. It does not tell you what
  selectors exist: fetch the page or its links first.
- Both together (`select` and `links: true`) list the links inside the matches.
- Both need an HTML page. They fail for PDFs and other files.

## Habits

1. Search first when you do not have a URL. Do not guess URLs.
2. Open the one or two most relevant results, not all of them.
3. Quote or summarize what the page says and name the URL it came from.
4. If `fetch` fails, say so. Try a different result from `search` before giving up.
5. `!!` shortcuts (a query starting with `!!`) are not supported by `search`.
