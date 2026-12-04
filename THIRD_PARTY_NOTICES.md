# Third-party notices

sharp-search-go is a Go port of [Belluxx/sharp-search](https://github.com/Belluxx/sharp-search)
(MIT). The tool definitions, the fetch logic and the bot-check approach come from that project.

## RustXNG (shipped next to the program in the release archives)

Search is done by [RustXNG](https://github.com/vbassov/rustxng), a SearXNG-compatible metasearch
engine written in Rust, licensed under the **GNU AGPL-3.0**. It runs as a separate process, started
by sharp-search on 127.0.0.1, and is not linked into the Go program. The original repository was
removed; <https://github.com/vbassov/rustxng> is our fork of the mirror
<https://github.com/nukularai/rustxng>, kept unchanged so that the source stays available.

- Source code of the exact version shipped: the commit named in `.github/workflows/release.yml`
  (`RUSTXNG_COMMIT`) of <https://github.com/vbassov/rustxng>.
- License text: <https://www.gnu.org/licenses/agpl-3.0.txt>

If you receive the binary, you may ask for the corresponding source from the repository that
published it, or take it from the link above.

## Go modules (compiled into the program)

| Module | License |
|---|---|
| github.com/modelcontextprotocol/go-sdk | Apache-2.0 (moving from MIT) |
| github.com/bogdanfinn/tls-client, bogdanfinn/utls | BSD-3-Clause |
| github.com/bogdanfinn/fhttp | BSD-3-Clause (a fork of Go's net/http; no separate LICENSE file in the repository) |
| github.com/dop251/goja, goja_nodejs | MIT |
| github.com/andybalholm/cascadia | BSD-2-Clause |
| golang.org/x/net, x/text, x/sys, x/crypto | BSD-3-Clause |

Run `go list -m all` for the full list of indirect dependencies.
