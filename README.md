# sharp-search-go

An MCP server that gives an agent two tools: `search` (web search) and `fetch` (read a page as Markdown).
One Go binary with no CGO, plus a small search engine ([RustXNG](https://github.com/vbassov/rustxng), our fork of a mirror, because the original repository was removed) that
it starts as a child process. No Docker, no browser, no API keys.

A Go rewrite of [Belluxx/sharp-search](https://github.com/Belluxx/sharp-search) (Python + SearXNG + Deno).

## Install

### As a Codex plugin

With a Codex CLI that supports `git-subdir` marketplaces, run:

```
codex plugin marketplace add vbassov/sharp-search-go
codex plugin add sharp-search-windows-x64@sharp-search-go
```

Replace `windows-x64` with `linux-x64`, `linux-arm64`, `macos-x64` or `macos-arm64`
as needed. Start a new session and ask Codex to use Sharp Search. The plugin
includes both binaries and the `web` skill. It uses the `standard` profile
(API sources only). For a different profile, use the manual MCP setup below
and append `--profile` with the desired value.

Tagged releases publish native plugins on the `codex-plugins` branch and generate
`.agents/plugins/marketplace.json` on `main` pinned to that release's plugin commit.
The marketplace becomes available after the first such release. Manual workflow
runs only produce build artifacts.

### As a Claude Code plugin

Each platform is its own plugin, because a plugin is one folder and holds one binary.

```
claude plugin marketplace add vbassov/sharp-search-go
claude plugin install sharp-search-windows-x64@sharp-search-go
```

Replace `windows-x64` with `linux-x64`, `linux-arm64`, `macos-x64` or `macos-arm64`.
The plugin also carries a small `web` skill that tells the agent when to prefer `fetch` and how to read long pages.
The tools show up as `mcp__plugin_sharp-search-<platform>_sharp-search__search` and `...__fetch`.

### From a release

1. Download `sharp-search-<version>-<platform>` from the [releases](https://github.com/vbassov/sharp-search-go/releases) page.
2. Unpack it. Keep `sharp-search` and `rustxng` in the same folder.
3. Register it in any MCP client, for example:

```
claude mcp add sharp-search -- /path/to/sharp-search
codex mcp add sharp-search -- /path/to/sharp-search
```

### From source

```
go build -o sharp-search .
```

You also need a `rustxng` binary. Put it next to `sharp-search`, on `PATH`, or point `RUSTXNG_BIN` at it.

## Options

| Flag | Effect |
| --- | --- |
| `--http` | Serve streamable HTTP instead of stdio. |
| `--addr host:port` | Address for `--http`. |
| `--no-fallbacks` | Do not retry blocked pages with link-preview user agents (Slackbot, Twitterbot). |
| `--profile standard\|full\|clean` | Which providers RustXNG searches. `standard` (the default) has no web search engines, only APIs such as Wikipedia and GitHub. `full` adds web search providers (Yahoo, Naver, Keenable, Fynd) whose terms forbid automated use; read them first and use it for private purposes only. The Claude Code plugin starts with `--profile full`. |
| `--save-dir folder` | A long page is also saved there automatically, as one Markdown file, and `fetch` ends its answer with the path, so that the agent can search or read the file instead of paging through it. Files older than a day are deleted when the server starts (only the ones it wrote on its own, not the ones the agent named with `save_to`). It is also where a plain `save_to` name goes. Without it, nothing is saved unless the agent passes `save_to` with a full path. The Claude Code plugin uses its data folder (`${CLAUDE_PLUGIN_DATA}/pages`). |
| `--scripts` | Run the JavaScript of bot-check pages in a sandboxed child process. Off by default. |

## Tools

- `search(query, limit?)`: title, URL and snippet of each result. `limit` defaults to 8 and is at most 20.
- `fetch(url, offset?, select?, links?, max_chars?, save_to?)`: a page as Markdown, in chunks of 40,000 characters (about
  10,000 tokens). A long page ends with the `offset` to pass for the next chunk, and with the path of the
  saved file if `--save-dir` is set. `max_chars` changes the chunk size, up to 200,000: the tool also tells
  Claude Code (`anthropic/maxResultSizeChars`) that its results may be that long, because Claude Code
  otherwise puts a result of more than 50,000 characters in a file. `select` is a CSS selector and returns
  only the matching elements. `links: true` returns only the links (those inside the matches, if `select`
  is given). `save_to` saves the whole text to a file the agent chooses on that call: a full path anywhere
  the user can write (folders are created), or a name in the save folder. It never replaces a file.
  **The agent, not the server, picks the place, and a web page can try to talk it into a bad one**
  (a startup folder, a hidden configuration folder). The tool description and the skill tell the agent to
  choose the path itself, never from a page, but that is an instruction to a model, not a lock.
  `select`, `links`, `max_chars` and `save_to` are not in the Python version. Only HTML and text pages are
  read: a PDF gives `not a text page: application/pdf`. A page is downloaded up to 6 MiB.

## How it works

- `fetch` talks TLS like Safari (`bogdanfinn/tls-client`) and connects only to the IP it resolved, so a
  redirect or DNS answer cannot reach private addresses. It follows at most 5 redirects, reads at most 6 MiB,
  and gives up after 30 s.
- The HTML to Markdown step is a port of the Python walker, checked against 102 fixtures made by the Python version.
- `search` runs `rustxng` on a free loopback port and queries its JSON API. The child dies with the parent
  (Job Object on Windows, `Pdeathsig` on Linux).
- `--scripts` runs a JavaScript solver (goja) in a child process with time and memory limits. It gave no extra
  pages in the benchmark, so it is off.

## Results

61 live bot-protected pages (`go run ./cmd/bots`): 39 to 41 readable across runs (it varies by one or two between
runs), the same as the Python version.

Speed and memory, against the Python version with the same RustXNG (Windows 11, one run each, a home
connection, so the network dominates and small differences are noise):

| | Go | Python |
| --- | --- | --- |
| Ready to answer | 0.3 to 1.1 s | 5.5 s |
| Memory at rest (server and RustXNG) | 41 to 45 MB | 77 MB |
| After 3 searches and 4 pages | 100 MB | 95 MB |
| `search` | 0.8 to 1.3 s | 0.5 to 1.2 s |
| `fetch` of a Wikipedia article | 0.7 to 1.2 s | 1.0 to 1.7 s |
| `fetch` of a 540 KiB page | 0.5 s | 0.3 s |
| What to install | one 37 MB program and RustXNG | Python and its packages, and RustXNG |

The Go version wins on start and on memory at rest. Once pages are loaded the two are about the same.
Pages are kept as text for `offset`: four multi-MB books (about 14 MB of text) brought the Go version to
162 MB, so sixteen 6 MiB pages could take several hundred MB. Only the newest 16 pages are kept.

## Licenses

The Go code is MIT. The release archives also contain RustXNG, which is AGPL-3.0. See
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for its source and the Go module licenses.

Thanks to Belluxx for the original design.
